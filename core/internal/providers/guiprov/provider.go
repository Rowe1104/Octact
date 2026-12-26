// Package guiprov owns opaque desktop leases. Native identifiers never cross RPC.
package guiprov

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"

	p "octact/core/internal/protocol"
	"octact/core/ports"
)

const (
	stale       p.Code = "ERR_ELEMENT_STALE"
	missing     p.Code = "ERR_WINDOW_NOT_FOUND"
	sessionLost p.Code = "ERR_SESSION_UNAVAILABLE"
)

type lease struct {
	owner  string
	window ports.Window
	until  time.Time
	layout [32]byte
	refs   map[string]ports.Element
}
type Provider struct {
	Desktop ports.Desktop
	Now     func() time.Time
	mu      sync.Mutex
	session string
	windows map[string]*lease
}
type Call struct {
	Owner, Method          string
	Payload                p.Object
	Edge, Quality, BlockMS int
	Admit                  func() error
	Write                  func([]byte) error
}

func opaque(prefix string) string {
	var data [18]byte
	rand.Read(data[:])
	return prefix + base64.RawURLEncoding.EncodeToString(data[:])
}
func (g *Provider) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}
func (g *Provider) probe(ctx context.Context) (ports.SessionInfo, error) {
	if g.Desktop == nil {
		return ports.SessionInfo{}, p.Code("ERR_UNAVAILABLE")
	}
	info, e := g.Desktop.Session(ctx)
	if e != "" || info.Generation == "" || info.Generation != g.session {
		g.windows = make(map[string]*lease)
		g.session = info.Generation
	}
	if e != "" {
		return info, p.Code(e)
	}
	if info.Generation == "" {
		return info, sessionLost
	}
	if len(info.Displays) == 0 {
		clear(g.windows)
		return info, p.Code("ERR_HEADLESS_DISPLAY")
	}
	return info, nil
}
func (g *Provider) Status(ctx context.Context) ([]ports.Display, error) {
	if !g.mu.TryLock() {
		return nil, p.Code("ERR_BUSY")
	}
	defer g.mu.Unlock()
	info, err := g.probe(ctx)
	return info.Displays, err
}

func (g *Provider) Run(ctx context.Context, c Call) (p.Object, error) {
	if c.Admit == nil || c.Owner == "" {
		return nil, p.Code("ERR_SCOPE_DENIED")
	}
	if err := p.ValidateMethodPayload(c.Method, c.Payload); err != nil {
		return nil, err
	}
	var generation string
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		result, err := g.once(ctx, c, &generation)
		if err != nil || result != nil {
			return result, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
func (g *Provider) once(ctx context.Context, c Call, generation *string) (p.Object, error) {
	if !g.mu.TryLock() {
		return nil, p.Code("ERR_BUSY")
	}
	defer g.mu.Unlock()
	if err := c.Admit(); err != nil {
		return nil, err
	}
	info, err := g.probe(ctx)
	if err != nil {
		return nil, err
	}
	if *generation != "" && *generation != info.Generation {
		return nil, sessionLost
	}
	*generation = info.Generation
	windows, e := g.Desktop.Windows(ctx, info.Generation)
	if e != "" {
		clear(g.windows)
		return nil, p.Code(e)
	}
	current := make(map[string]ports.Window)
	for _, w := range windows {
		if w.Session != info.Generation || w.ID == "" {
			clear(g.windows)
			return nil, sessionLost
		}
		current[w.ID] = w
	}
	for id, l := range g.windows {
		w, ok := current[l.window.ID]
		if !ok || w.PID != l.window.PID || !g.now().Before(l.until) {
			delete(g.windows, id)
			continue
		}
		if w.Physical != l.window.Physical || w.Logical != l.window.Logical || w.Minimized != l.window.Minimized {
			l.refs = nil
		}
		l.window = w
	}
	if err = c.Admit(); err != nil {
		return nil, err
	}
	a := c.Payload
	query, _ := a["query"].(string)
	matches := func(s string) bool { return strings.Contains(norm.NFC.String(s), norm.NFC.String(query)) }
	ok := p.Object{"ok": true}
	if c.Method == "gui.windows" {
		if len(g.windows)+min(len(windows), 128) > 4096 {
			return nil, p.ErrLimit
		}
		items := []p.Object{}
		for _, w := range windows[:min(len(windows), 128)] {
			id := opaque("w")
			g.windows[id] = &lease{owner: c.Owner, window: w, until: g.now().Add(30 * time.Second)}
			items = append(items, p.Object{"window": id, "pid": w.PID, "title": label(w.Title), "elevated": w.Elevated, "minimized": w.Minimized, "logical": w.Logical, "physical": w.Physical})
		}
		return p.Object{"items": items, "truncated": len(windows) > 128}, nil
	}
	if c.Method == "gui.wait" && a["window"] == nil {
		found := slices.ContainsFunc(windows, func(w ports.Window) bool { return matches(w.Title) })
		if found == (a["condition"] == "appeared") {
			return ok, nil
		}
		return nil, nil
	}
	id, _ := a["window"].(string)
	l := g.windows[id]
	if l == nil || l.owner != c.Owner {
		return nil, missing
	}
	w := l.window
	admit := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !g.now().Before(l.until) {
			return missing
		}
		return c.Admit()
	}
	var nodes []ports.Element
	if c.Method == "gui.snapshot" || c.Method == "gui.wait" || a["ref"] != nil {
		nodes, e = g.Desktop.Controls(ctx, w)
		if e != "" {
			if e == "ERR_DESKTOP_LOCKED" || e == "ERR_SESSION_UNAVAILABLE" || e == "ERR_UNAVAILABLE" {
				clear(g.windows)
			}
			l.refs = nil
			return nil, p.Code(e)
		}
		if err = admit(); err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(nodes)
		layout := sha256.Sum256(raw)
		for _, other := range g.windows {
			if other.window.ID == w.ID && (layout != other.layout || c.Method == "gui.snapshot" && other.owner == c.Owner) {
				other.refs = nil
			}
		}
		l.layout = layout
	}
	switch c.Method {
	case "gui.wait":
		for _, n := range nodes {
			if matches(n.Name) && (a["condition"] == "text" || n.Enabled) {
				return ok, nil
			}
		}
		return nil, nil
	case "gui.snapshot":
		limit := integer(a, "max_elements", 120)
		l.refs = make(map[string]ports.Element)
		byID := map[string]string{}
		items := []p.Object{}
		truncated := false
		for _, n := range nodes {
			if !matches(n.Name) {
				continue
			}
			if len(items) == limit {
				truncated = true
				break
			}
			ref := opaque("e")
			l.refs[ref] = n
			item := p.Object{"ref": ref, "name": label(n.Name), "role": n.Role, "enabled": n.Enabled, "bounds": n.Bounds}
			if parent := byID[n.Parent]; parent != "" {
				item["parent"] = parent
			}
			byID[n.ID] = ref
			items = append(items, item)
		}
		return p.Object{"items": items, "truncated": truncated}, nil
	case "gui.ocr":
		var region *ports.Bounds
		if a["region"] != nil {
			b, _ := json.Marshal(a["region"])
			if json.Unmarshal(b, &region) != nil {
				return nil, p.ErrParams
			}
		}
		words, e := g.Desktop.OCR(ctx, w, region)
		if e != "" {
			return nil, p.Code(e)
		}
		if err = admit(); err != nil {
			return nil, err
		}
		return p.Object{"items": append([]ports.Word{}, words[:min(256, len(words))]...), "truncated": len(words) > 256}, nil
	case "gui.capture":
		if c.Write == nil {
			return nil, p.ErrStream
		}
		frame, e := g.Desktop.Capture(ctx, w)
		if e != "" {
			return nil, p.Code(e)
		}
		data, err := Encode(ctx, frame, min(c.Edge, integer(a, "max_edge", 1280)), integer(a, "quality", c.Quality))
		if err != nil {
			return nil, err
		}
		for b := range slices.Chunk(data, p.MaxChunk) {
			if err = admit(); err != nil {
				return nil, err
			}
			if err = c.Write(b); err != nil {
				return nil, err
			}
		}
		return p.Object{"mime": "image/jpeg", "bytes": len(data), "sha256": digest(data), "logical_width": w.Logical.Width, "logical_height": w.Logical.Height, "scale_factor": w.Scale}, nil
	case "gui.act":
		var act ports.Action
		b, _ := json.Marshal(a)
		if json.Unmarshal(b, &act) != nil {
			return nil, p.ErrParams
		}
		if act.Ref != "" {
			target, found := l.refs[act.Ref]
			if !found || !target.Enabled {
				return nil, stale
			}
			act.Target = &target
		}
		for i, m := range act.Modifiers {
			if m == "Primary" {
				m = info.Primary
				act.Modifiers[i] = m
			}
			if m == "" || slices.Contains(act.Modifiers[:i], m) {
				return nil, p.ErrParams
			}
		}
		if err = admit(); err == nil {
			err = g.Desktop.Act(ctx, w, act, c.BlockMS, admit)
		}
		if err != nil {
			var native ports.GUIError
			if errors.As(err, &native) {
				if native == "ERR_DESKTOP_LOCKED" || native == "ERR_SESSION_UNAVAILABLE" || native == "ERR_UNAVAILABLE" {
					clear(g.windows)
				}
				if native == "ERR_ELEMENT_STALE" {
					l.refs = nil
				}
				return nil, p.Code(native)
			}
			return nil, err
		}
		return ok, nil
	}
	return nil, p.ErrMethod
}
func label(s string) string { r := []rune(s); return string(r[:min(len(r), 256)]) }
func integer(a p.Object, key string, def int) int {
	if n, ok := a[key].(json.Number); ok {
		return p.Integer(n)
	}
	return def
}
