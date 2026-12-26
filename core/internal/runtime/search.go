package runtime

import (
	"context"
	"encoding/json"
	"path/filepath"

	"octact/core/internal/audit"
	"octact/core/internal/pathguard"
	"octact/core/ports"
)

func (d *daemon) searchAudit(ctx context.Context, a object, id string) (object, error) {
	q := audit.Query{From: text(a, "from"), To: text(a, "to"), Direction: text(a, "direction"), Subject: text(a, "subject"), Method: text(a, "method"), RequestID: text(a, "request_id"), Result: text(a, "result")}
	page, e := d.log.Search(d.owner.AccountID, q, text(a, "cursor"))
	if e != nil {
		return nil, e
	}
	path := text(a, "export")
	if path != "" {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return nil, pathguard.Denied
		}
		if !d.Host.Review(ctx, "audit export", path) {
			return nil, auth
		}
		if e = d.exportAudit(ctx, path, id, q, page); e != nil {
			return nil, e
		}
	}
	return asObject(page, nil)
}

// Publish only complete, verified pages, without overwriting any existing file.
func (d *daemon) exportAudit(ctx context.Context, path, id string, q audit.Query, page audit.Page) error {
	g := d.syncer.Guard()
	name := filepath.Base(path)
	pin, e := g.PinNew(filepath.ToSlash(filepath.Dir(path)), name, pathguard.Write)
	if e != nil {
		return e
	}
	defer pin.Close()
	tmp := ports.Entry{Dir: g.Staging(), Name: "export-" + id}
	f, e := d.Host.Create(tmp, ports.CreateOptions{Private: true})
	if e != nil {
		return ioError
	}
	defer func() {
		if tmp.Expected != (ports.Identity{}) {
			_ = d.Host.Remove(tmp)
		}
	}()
	write := func() error {
		enc := json.NewEncoder(f)
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			for _, r := range page.Items {
				if enc.Encode(r) != nil {
					return ioError
				}
			}
			if page.Next == "" {
				break
			}
			page, e = d.log.Search(d.owner.AccountID, q, page.Next)
			if e != nil {
				return e
			}
		}
		if f.Sync() != nil {
			return ioError
		}
		return nil
	}
	err := write()
	closeErr := f.Close()
	h, e := tmp.Dir.Child(tmp.Name)
	if e != nil {
		return ioError
	}
	tmp.Expected = h.ID()
	h.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return ioError
	}
	if ctx.Err() != nil || d.paused() || pin.Recheck() != nil {
		return pathguard.Denied
	}
	if d.Host.Publish(tmp, ports.Entry{Dir: pin.Parent(), Name: name}, "") != nil {
		return ioError
	}
	tmp.Expected = ports.Identity{}
	return nil
}
