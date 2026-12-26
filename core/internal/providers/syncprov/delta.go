package syncprov

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"octact/core/internal/pathguard"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

type Delta struct {
	Revision string `json:"revision"`
	Changes  []Item `json:"changes"`
	Bytes    int64  `json:"bytes"`
	SHA256   string `json:"sha256"`
}

// Sink writes raw bytes and must emit the transport EOF on End. A failed
// transfer must be aborted by the caller, never retried under a fresh ID.
type Sink interface {
	io.Writer
	End() error
}

func parent(p string) string {
	d := path.Dir(p)
	if d == "." {
		return ""
	}
	return d
}

type index map[string]Item

func (idx index) add(i Item) error {
	key := fold(i.Path)
	if old, ok := idx[key]; ok {
		if old.Path != i.Path {
			return pathguard.Conflict
		}
		if old.Kind != i.Kind {
			return protocol.ErrParams
		}
	}
	idx[key] = i
	return nil
}

func validate(items []Item) (index, int64, error) {
	if len(items) > maxItems {
		return nil, 0, protocol.ErrLimit
	}
	var total int64
	idx := index{}
	for j, i := range items {
		if pathguard.ValidateRelative(i.Path) != nil {
			return nil, 0, pathguard.Denied
		}
		if !norm.NFC.IsNormalString(i.Path) {
			return nil, 0, pathguard.Conflict
		}
		if utf8.RuneCountInString(i.Path) > 1024 || i.Size > maxBytes {
			return nil, 0, protocol.ErrLimit
		}
		if j > 0 && items[j-1].Path >= i.Path {
			return nil, 0, protocol.ErrParams
		}
		switch i.Kind {
		case "file":
			if i.Size < 0 || !digest(i.SHA256) {
				return nil, 0, protocol.ErrParams
			}
			total += i.Size
		case "dir":
			if i.Size != 0 || i.SHA256 != "" || i.Executable {
				return nil, 0, protocol.ErrParams
			}
		default:
			return nil, 0, protocol.ErrParams
		}
		if err := idx.add(i); err != nil {
			return nil, 0, err
		}
		for p := parent(i.Path); p != ""; p = parent(p) {
			if _, ok := idx[fold(p)]; ok {
				if err := idx.add(Item{Path: p, Kind: "dir"}); err != nil {
					return nil, 0, err
				}
				break
			}
			if err := idx.add(Item{Path: p, Kind: "dir"}); err != nil {
				return nil, 0, err
			}
		}
	}
	return idx, total, nil
}

func (d Delta) validate() error {
	_, n, err := validate(d.Changes)
	if err != nil {
		return err
	}
	if n > maxBytes || d.Bytes > maxBytes {
		return protocol.ErrLimit
	}
	if !digest(d.Revision) || !digest(d.SHA256) {
		return protocol.ErrParams
	}
	if n != d.Bytes {
		return Mismatch
	}
	return frame(d)
}

func (e *Engine) PlanDelta(ctx context.Context, t Ticket, source string, target Manifest) (Delta, error) {
	gate := e.gate(ctx, t, false)
	l, err := e.acquire(source, false, gate)
	if err != nil {
		return Delta{}, err
	}
	defer e.release(l)
	idx, _, err := validate(target.Items)
	if err != nil {
		return Delta{}, err
	}
	if err := frame(target); err != nil {
		return Delta{}, err
	}
	if target.Skipped < 0 || target.Skipped > 1<<31-1 {
		return Delta{}, protocol.ErrParams
	}
	if revision(target.Items) != target.Revision {
		return Delta{}, Mismatch
	}
	tr, err := e.scan(source, l.root, gate)
	if err != nil {
		return Delta{}, err
	}
	if e.sourceOnly && tr.Skipped != 0 {
		return Delta{}, pathguard.Protected
	}
	d := Delta{Revision: target.Revision, Changes: []Item{}}
	for _, n := range tr.nodes {
		i := n.item
		old, exists := idx[fold(i.Path)]
		if exists {
			if old.Path != i.Path {
				return Delta{}, pathguard.Conflict
			}
			if old.Kind != i.Kind {
				return Delta{}, protocol.ErrParams
			}
			if old == i {
				continue
			}
		}
		d.Changes = append(d.Changes, i)
		d.Bytes += i.Size
		if d.Bytes > maxBytes || len(d.Changes) > maxItems {
			return Delta{}, protocol.ErrLimit
		}
	}
	slices.SortFunc(d.Changes, func(a, b Item) int { return strings.Compare(a.Path, b.Path) })
	d.SHA256, err = e.pack(source, tr, d, nil, gate)
	if err != nil {
		return Delta{}, err
	}
	if err := d.validate(); err != nil {
		return Delta{}, err
	}
	return d, nil
}

// A source may grow while it is being read. Never emit bytes beyond
// the digest-bound size, even on a subsequently aborted stream.
type fileWriter struct {
	dst       io.Writer
	remaining int64
}

func (w *fileWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, Mismatch
	}
	n, err := w.dst.Write(p)
	w.remaining -= int64(n)
	return n, err
}

func (e *Engine) pack(base string, tr *tree, d Delta, w io.Writer, gate check) (string, error) {
	h := sha256.New()
	// Reuse one frame per pack. Full reads then need one IPC and one
	// transport chunk instead of two default 32 KiB copies.
	buf := make([]byte, protocol.MaxChunk)
	var dst io.Writer = h
	if w != nil {
		dst = io.MultiWriter(h, w)
	}
	for _, i := range d.Changes {
		if err := gate(); err != nil {
			return "", err
		}
		n, ok := tr.nodes[i.Path]
		if !ok || n.item != i {
			return "", Mismatch
		}
		p, err := e.guard.Pin(base, n.raw, pathguard.Read)
		if err != nil {
			return "", err
		}
		if p.Target().ID() != n.id {
			p.Close()
			return "", Busy
		}
		if i.Kind == "file" {
			entry := ports.Entry{Dir: p.Parent(), Name: path.Base(n.raw), Expected: n.id}
			actual, _, err := e.hashFileBuffer(entry, false, &fileWriter{dst, i.Size}, gate, buf)
			actual.Path = i.Path
			if err != nil || actual != i {
				p.Close()
				if err != nil {
					return "", err
				}
				return "", Mismatch
			}
		}
		err = p.Recheck()
		p.Close()
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), gate()
}

func (e *Engine) PackDelta(ctx context.Context, t Ticket, source string, d Delta, w Sink) error {
	gate := e.gate(ctx, t, false)
	l, err := e.acquire(source, false, gate)
	if err != nil {
		return err
	}
	defer e.release(l)
	if w == nil {
		return protocol.ErrParams
	}
	if err = d.validate(); err != nil {
		return err
	}
	tr, err := e.scan(source, l.root, gate)
	if err != nil {
		return err
	}
	sum, err := e.pack(source, tr, d, w, gate)
	if err != nil {
		return err
	}
	if sum != d.SHA256 {
		return Mismatch
	}
	if w.End() != nil {
		return protocol.ErrStream
	}
	return nil
}
