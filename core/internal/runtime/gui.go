package runtime

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"time"

	"octact/core/internal/identity"
	"octact/core/internal/ipc"
	"octact/core/internal/pathguard"
	"octact/core/internal/policy"
	p "octact/core/internal/protocol"
	"octact/core/internal/providers/guiprov"
	"octact/core/internal/transport"
	"octact/core/ports"
)

type clientWindow struct {
	target, handle string
	until          time.Time
}

// Each stdio bridge exchanges per-process opaque aliases. The underlying
// target handles never leave the bridge, including in structuredContent.
func (c *Client) guiInvoke(ctx context.Context, r p.Invocation) (p.Reply, error) {
	if id, ok := r.Payload["window"].(string); ok {
		c.guiMu.Lock()
		w, found := c.handles[id]
		c.guiMu.Unlock()
		if !found || w.target != r.Target || !time.Now().Before(w.until) {
			return p.Reply{}, p.Code("ERR_WINDOW_NOT_FOUND")
		}
		r.Payload = maps.Clone(r.Payload)
		r.Payload["window"] = w.handle
	}
	reply, err := c.invoke(ctx, r, nil, nil)
	if err == nil && r.Method == "gui.windows" {
		c.guiMu.Lock()
		defer c.guiMu.Unlock()
		now := time.Now()
		for key, w := range c.handles {
			if !now.Before(w.until) {
				delete(c.handles, key)
			}
		}
		rows := reply.Result["items"].([]any)
		if len(c.handles)+len(rows) > 4096 {
			return p.Reply{}, p.ErrLimit
		}
		for _, row := range rows {
			alias, err := ipc.GenerateNonce()
			if err != nil {
				return p.Reply{}, err
			}
			item := row.(object)
			c.handles[alias] = clientWindow{r.Target, text(item, "window"), now.Add(30 * time.Second)}
			item["window"] = alias
		}
	}
	return reply, err
}

func (d *daemon) displays(ctx context.Context) ([]ports.Display, any) {
	list, err := d.gui.Status(ctx)
	if err != nil {
		return []ports.Display{}, string(code(err))
	}
	return list, nil
}
func (d *daemon) desktopCall(ctx context.Context, a access, method string, payload object, s stream) (object, error) {
	rules, err := d.pol.ProviderSnapshot(a.authority, method)
	if err != nil {
		return nil, err
	}
	edge, q, block := rules.GUI()
	owner := fmt.Sprintf("%s/%d/%d/%d/%x", a.subject.Identity, a.subject.Generation, a.gen, a.v.generation, transport.ControlLease(ctx))
	return asObject(d.gui.Run(ctx, guiprov.Call{Owner: owner, Method: method, Payload: payload, Edge: edge, Quality: q, BlockMS: block, Write: s.write, Admit: func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return a.check(ctx, method, payload)
	}}))
}

// Buffer at most one bounded image until the final digest and success are known.
// This is also the Yamux -> local IPC relay. No unverified bytes reach a client.
func (d *daemon) capture(ctx context.Context, ch *ipc.Channel, rpc object, target string) (object, error) {
	var buf bytes.Buffer
	s := stream{write: func(b []byte) error {
		if buf.Len()+len(b) > p.MaxJPEG {
			return p.ErrLimit
		}
		_, err := buf.Write(b)
		return err
	}}
	res, err := d.dispatch(ctx, identity.Peer{}, target, rpc, s)
	if err != nil {
		return nil, err
	}
	if err = p.VerifyCapture(res, buf.Bytes()); err != nil {
		return nil, err
	}
	if err = ch.Send(object{"op": "blob", "bytes": res["bytes"], "sha256": res["sha256"]}); err != nil {
		return nil, err
	}
	if _, err = (sink{ch}).Write(buf.Bytes()); err != nil {
		return nil, err
	}
	return res, ch.End()
}
func (c *Client) ExportJPEG(ctx context.Context, path string, r p.Reply) error {
	if c.role != ipc.RoleCLI || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return pathguard.Denied
	}
	if e := p.VerifyCapture(r.Result, r.Capture); e != nil {
		return e
	}
	raw, e := c.readPolicy()
	if e != nil {
		return e
	}
	store := new(policy.Store)
	if e = store.Apply(raw); e != nil {
		return e
	}
	_, read, write, globs := store.FileRules()
	guard, e := pathguard.New(c.Host, pathguard.Config{Private: c.private, Read: read, Write: write, Globs: globs})
	if e != nil {
		return e
	}
	defer guard.Close()
	pin, e := guard.PinNew(filepath.Dir(path), filepath.Base(path), pathguard.Write)
	if e != nil {
		return e
	}
	defer pin.Close()
	if e = pin.Recheck(); e != nil {
		return e
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	f, e := c.Host.Create(ports.Entry{Dir: pin.Parent(), Name: filepath.Base(path)}, ports.CreateOptions{Private: true})
	if e != nil {
		return ioError
	}
	n, e := f.Write(r.Capture)
	if e == nil {
		e = f.Sync()
	}
	if f.Close() != nil || e != nil || n != len(r.Capture) {
		return ioError
	}
	return nil
}
