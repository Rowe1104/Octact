package syncprov

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"octact/core/internal/pathguard"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

type Item struct {
	Path       string `json:"path"`
	Kind       string `json:"kind"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
	Executable bool   `json:"executable"`
}

type Manifest struct {
	Revision string `json:"revision"`
	Items    []Item `json:"items"`
	Skipped  int    `json:"skipped"`
}

type tree struct {
	Manifest
	nodes map[string]node
}

type node struct {
	item Item
	id   ports.Identity
	raw  string
}

func (i Item) MarshalJSON() ([]byte, error) {
	if i.Kind == "dir" {
		return json.Marshal(struct {
			Kind string `json:"kind"`
			Path string `json:"path"`
		}{i.Kind, i.Path})
	}
	type wire Item
	return json.Marshal(wire(i))
}

// The v1 subset has ASCII keys and exact integers. Validated path names
// cannot contain quote, backslash or controls. In particular, & and U+2028
// are literal bytes in JCS even though encoding/json escapes them.
func revision(items []Item) string {
	h := sha256.New()
	io.WriteString(h, "[")
	for j, i := range items {
		if j > 0 {
			io.WriteString(h, ",")
		}
		if i.Kind == "dir" {
			fmt.Fprintf(h, `{"kind":"dir","path":"%s"}`, i.Path)
		} else {
			fmt.Fprintf(h, `{"executable":%t,"kind":"file","path":"%s","sha256":"%s","size":%d}`, i.Executable, i.Path, i.SHA256, i.Size)
		}
	}
	io.WriteString(h, "]")
	return hex.EncodeToString(h.Sum(nil))
}

func frame(v any) error {
	// Reserve the largest valid response ID and envelope.
	b, err := json.Marshal(v)
	if err != nil || len(b)+len(`{"jsonrpc":"2.0","id":"","result":}`)+64 > protocol.MaxControl {
		return protocol.ErrLimit
	}
	return nil
}

func fold(p string) string { return norm.NFC.String(cases.Fold().String(norm.NFC.String(p))) }
func digest(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil && len(s) == 64 && strings.ToLower(s) == s
}

type checkedReader struct {
	r     io.Reader
	check check
}

func (r checkedReader) Read(b []byte) (int, error) {
	if err := r.check(); err != nil {
		return 0, err
	}
	n, err := r.r.Read(b[:min(len(b), protocol.MaxChunk)])
	if fail := r.check(); fail != nil {
		return 0, fail
	}
	if n == 0 && err == nil {
		return 0, IO
	}
	return n, err
}

func safe(err error) error {
	if code, ok := err.(protocol.Code); ok {
		return code
	}
	return IO
}

// hashFile reads through a freshly checked handle and optionally emits
// the same bytes. No unbounded in-memory file or stream buffering.
func (e *Engine) hashFile(entry ports.Entry, strict bool, w io.Writer, gate check) (Item, ports.Security, error) {
	return e.hashFileBuffer(entry, strict, w, gate, nil)
}

func (e *Engine) hashFileBuffer(entry ports.Entry, strict bool, w io.Writer, gate check, buf []byte) (Item, ports.Security, error) {
	var i Item
	f, s, err := e.fs.Read(entry, strict)
	if err != nil {
		return i, s, IO
	}
	h := sha256.New()
	var dst io.Writer = h
	if w != nil {
		dst = io.MultiWriter(h, w)
	}
	n, err := io.CopyBuffer(dst, io.LimitReader(checkedReader{f, gate}, maxBytes+1), buf)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return i, s, safe(err)
	}
	if n > maxBytes {
		return i, s, protocol.ErrLimit
	}
	return Item{Kind: "file", Size: n, SHA256: hex.EncodeToString(h.Sum(nil)), Executable: s.Mode&0111 != 0}, s, nil
}

func (e *Engine) Manifest(ctx context.Context, t Ticket, base string) (Manifest, error) {
	gate := e.gate(ctx, t, false)
	l, err := e.acquire(base, false, gate)
	if err != nil {
		return Manifest{}, err
	}
	defer e.release(l)
	tree, err := e.scan(base, l.root, gate)
	if err != nil {
		return Manifest{}, err
	}
	return tree.Manifest, nil
}

func (e *Engine) scan(base string, root *pathguard.Pin, gate check) (*tree, error) {
	tr := &tree{Manifest: Manifest{Items: []Item{}}, nodes: map[string]node{}}
	var walk func(ports.Handle, string) error
	walk = func(dir ports.Handle, prefix string) error {
		names, err := dir.Names()
		if err != nil {
			return IO
		}
		seen := map[string]bool{}
		for _, name := range names {
			if err := gate(); err != nil {
				return err
			}
			raw := prefix + name
			if err := e.guard.CheckName(base, raw); err != nil {
				if err == pathguard.Protected {
					if tr.Skipped == 1<<31-1 {
						return protocol.ErrLimit
					}
					tr.Skipped++
					continue
				}
				return err
			}
			key := fold(name)
			if seen[key] {
				return pathguard.Conflict
			}
			seen[key] = true
			path := norm.NFC.String(raw)
			if utf8.RuneCountInString(path) > 1024 {
				return protocol.ErrLimit
			}
			h, err := dir.Child(name)
			if errors.Is(err, ports.ErrLocked) {
				return IO
			}
			if err != nil {
				return pathguard.Denied
			}
			id := h.ID()
			if e.guard.IsPrivate(id) {
				h.Close()
				if tr.Skipped == 1<<31-1 {
					return protocol.ErrLimit
				}
				tr.Skipped++
				continue
			}
			if id.Volume != dir.ID().Volume {
				h.Close()
				return pathguard.Denied
			}
			i := Item{Kind: "dir", Path: path}
			before := len(tr.Items)
			if id.Directory {
				err = walk(h, raw+"/")
			} else {
				i, _, err = e.hashFile(ports.Entry{Dir: dir, Name: name, Expected: id}, false, nil, gate)
				i.Path = path
			}
			h.Close()
			if err != nil {
				return err
			}
			if before == len(tr.Items) {
				if before >= maxItems {
					return protocol.ErrLimit
				}
				tr.Items = append(tr.Items, i)
			}
			tr.nodes[path] = node{i, id, raw}
		}
		return nil
	}
	if err := walk(root.Target(), ""); err != nil {
		return nil, err
	}
	if err := root.Recheck(); err != nil {
		return nil, err
	}
	if err := gate(); err != nil {
		return nil, err
	}
	slices.SortFunc(tr.Items, func(a, b Item) int { return strings.Compare(a.Path, b.Path) })
	tr.Revision = revision(tr.Items)
	if err := frame(tr.Manifest); err != nil {
		return nil, err
	}
	return tr, nil
}
