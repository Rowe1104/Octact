package node

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"hash"
	"strings"
	"sync"
	"time"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

// SnapshotOptions selects a view. MaxElements limits the view (including
// ancestors), never the number of edits required to reconstruct that view.
type SnapshotOptions struct {
	Query       string `json:"query,omitempty"`
	MaxElements int    `json:"max_elements,omitempty"`
	Since       string `json:"since,omitempty"`
	scope       string // trusted dispatch identity, never a request parameter
}

type snapshotScopeKey struct{}

func withSnapshotScope(ctx context.Context, scope string) context.Context {
	return context.WithValue(ctx, snapshotScopeKey{}, scope)
}

func snapshotScope(ctx context.Context) string {
	s, _ := ctx.Value(snapshotScopeKey{}).(string)
	return s
}

const (
	snapshotTTL   = 2 * time.Minute
	snapshotLimit = 10000
)

// Each Engine owns a zero-value-ready history. Only bounded opaque refs and
// keyed fingerprints survive a request, never queries, names, values or titles.
type snapshotCache struct {
	mu      sync.Mutex
	key     [32]byte
	history [16]snapshotEntry
	next    int
}

type snapshotEntry struct {
	id      string
	expires time.Time
	view    [32]byte
	rows    []snapshotRow
}

type snapshotRow struct {
	ref string
	sum [32]byte
}

func (c *snapshotCache) digest() hash.Hash {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.key == [32]byte{} {
		rand.Read(c.key[:])
	}
	return hmac.New(sha256.New, c.key[:])
}

// Publish immutable rows. Different clients can branch from the same base
// without advancing each other's cursor. Check expiry at lookup under lock.
func (c *snapshotCache) publish(since string, cur snapshotEntry) (snapshotEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	var base snapshotEntry
	for i, prev := range c.history {
		if !now.Before(prev.expires) {
			c.history[i] = snapshotEntry{}
		} else if prev.id == since && prev.view == cur.view {
			base = prev
		}
	}
	cur.expires = now.Add(snapshotTTL)
	c.history[c.next] = cur
	c.next = (c.next + 1) % len(c.history)
	return base, base.id != ""
}

// Keep platform order and references. Walking up only to a previously marked
// ancestor bounds the work even for deep, cyclic or out-of-order input.
func snapshotView(elems []ports.Element, query string) []ports.Element {
	if query == "" {
		return elems
	}
	index := make(map[string]int, len(elems))
	for i, el := range elems {
		index[el.ID] = i
	}
	keep := make([]bool, len(elems))
	match := func(s string) bool { return strings.Contains(strings.ToLower(s), query) }
	for i, el := range elems {
		if !match(el.Name) && !match(el.Role) && !match(el.AutomationID) && (el.Value == nil || !match(*el.Value)) {
			continue
		}
		for !keep[i] {
			keep[i] = true
			parent := elems[i].Parent
			j, ok := index[parent]
			if parent == "" || !ok {
				break
			}
			i = j
		}
	}
	var view []ports.Element
	for i, el := range elems {
		if keep[i] {
			view = append(view, el)
		}
	}
	return view
}

// Duplicate refs anywhere in the source make even a filtered subset
// ambiguous. Keep the legacy read available without a cursor.
func cacheableRefs(elems []ports.Element) bool {
	if len(elems) > snapshotLimit {
		return false
	}
	seen := make(map[string]bool, len(elems))
	for _, el := range elems {
		if el.ID == "" || len(el.ID) > 256 || seen[el.ID] {
			return false
		}
		seen[el.ID] = true
	}
	return true
}

func (e *Engine) snapshotResult(w ports.Window, elems []ports.Element, opts SnapshotOptions) (any, error) {
	if opts.MaxElements < 0 || opts.MaxElements > snapshotLimit {
		return nil, protocol.ErrParams
	}
	query := strings.ToLower(opts.Query)
	view := snapshotView(elems, query)
	total := len(view)
	if opts.MaxElements > 0 && total > opts.MaxElements {
		view = view[:opts.MaxElements]
	}
	out := result{"window": windowPayload(w), "total": total, "truncated": total > len(view), "delta": false, "fallback": opts.Since != ""}
	if opts.scope != "" && w.Session != "" && w.ID != "" && cacheableRefs(elems) {
		if err := e.snapshots.diff(out, w, view, opts, query); err != nil {
			return nil, err
		}
		if out["delta"] == true {
			return out, nil
		}
	}
	items := make([]result, len(view))
	for i, el := range view {
		items[i] = elementPayload(el)
	}
	out["elements"] = items
	return out, nil
}

func (c *snapshotCache) diff(out result, w ports.Window, view []ports.Element, opts SnapshotOptions, query string) error {
	mac := c.digest()
	enc := json.NewEncoder(mac)
	cur := snapshotEntry{id: rand.Text(), rows: make([]snapshotRow, len(view))}
	if err := enc.Encode([]any{opts.scope, w.Session, w.ID, w.PID, query, opts.MaxElements}); err != nil {
		return protocol.ErrIO
	}
	mac.Sum(cur.view[:0])
	for i := range view {
		el := &view[i]
		mac.Reset()
		// The wire payload distinguishes absent actions from an empty list,
		// whereas ports.Element omits both when encoded on its own.
		if el.Actions != nil {
			mac.Write([]byte{1})
		}
		if err := enc.Encode(el); err != nil {
			return protocol.ErrIO
		}
		row := &cur.rows[i]
		row.ref = strings.Clone(el.ID)
		mac.Sum(row.sum[:0])
	}
	base, ok := c.publish(opts.Since, cur)
	out["snapshot_id"] = cur.id
	if !ok {
		return nil
	}
	// Remove deleted refs and old versions of changed refs, then insert
	// elements at positions (zero-based, ascending). If surviving refs
	// changed order, send a replacement view instead of ambiguous edits.
	old := make(map[string]int, len(base.rows))
	for i, row := range base.rows {
		old[row.ref] = i
	}
	items := []result{}
	positions := []int{}
	last := -1
	for i, row := range cur.rows {
		if j, exists := old[row.ref]; exists {
			if j <= last {
				return nil
			}
			last = j
			delete(old, row.ref)
			if base.rows[j].sum == row.sum {
				continue
			}
		}
		items = append(items, elementPayload(view[i]))
		positions = append(positions, i)
	}
	removed := make([]string, 0, len(old))
	for _, row := range base.rows {
		if _, exists := old[row.ref]; exists {
			removed = append(removed, row.ref)
		}
	}
	out["delta"], out["fallback"] = true, false
	out["elements"], out["positions"], out["removed"] = items, positions, removed
	return nil
}
