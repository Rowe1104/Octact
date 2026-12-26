// Package syncprov implements offline v1 synchronization. The runtime owns
// authentication, audit, request reservation and stream attachment. No method
// starts a listener or retries a failed operation.
package syncprov

import (
	"context"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"octact/core/internal/latch"
	"octact/core/internal/pathguard"
	"octact/core/internal/policy"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

const (
	Busy     protocol.Code = "ERR_BUSY"
	IO       protocol.Code = "ERR_IO"
	Rollback protocol.Code = "ERR_ROLLBACK"
	Mismatch protocol.Code = "ERR_HASH_MISMATCH"
	maxBytes               = 512 << 20
	maxItems               = 1024
)

type Ticket struct {
	Authority  policy.Authority
	Generation uint64 // original latch generation
}

type Engine struct {
	fs                 ports.SyncFS
	guard              *pathguard.Guard
	policy             *policy.Store
	stop               *latch.Latch
	generation         uint64
	sourceOnly         bool
	lock               io.Closer
	mu                 sync.Mutex
	active             map[*lease]bool
	isolated           []isolation
	recovering, fenced bool
}

// Fence both the path and its original identity. A renamed or recreated
// subtree must not bypass an unresolved incident.
type isolation struct {
	base  string
	chain []ports.Identity
}

func rootKey(base string) string { return fold(strings.ReplaceAll(base, "\\", "/")) + "/" }

type lease struct {
	root  *pathguard.Pin
	chain []ports.Identity
	write bool
}

// Open obtains the exclusive, crash-released staging lease. Staging must
// be an installer-owned private directory exclusively for this engine.
// A reload requires draining and reopening with fresh guards.
func Open(fs ports.SyncFS, p *policy.Store, l *latch.Latch, private pathguard.Private) (*Engine, error) {
	if fs == nil || p == nil || l == nil {
		return nil, policy.ErrUnavailable
	}
	gen, read, write, globs := p.FileRules()
	if gen == 0 {
		return nil, policy.ErrPaused
	}
	g, err := pathguard.New(fs, pathguard.Config{Read: read, Write: write, Globs: globs, Private: private})
	if err != nil {
		return nil, err
	}
	lock, err := fs.Lock(filepath.Join(private.Staging, "sync.lock"))
	if err != nil {
		g.Close()
		return nil, Busy
	}
	e := &Engine{fs: fs, policy: p, stop: l, guard: g, generation: gen, lock: lock, active: make(map[*lease]bool)}
	if err = e.Recover(); err != nil {
		e.Close()
		return nil, err
	}
	return e, nil
}

// Close only after draining all users.
func (e *Engine) Close() error {
	e.guard.Close()
	if e.sourceOnly {
		return nil
	}
	return e.lock.Close()
}

type check func() error

func (e *Engine) gate(ctx context.Context, t Ticket, write bool) check {
	return func() error {
		if e.sourceOnly {
			if write {
				return policy.ErrScope
			}
		} else if err := e.stop.Admit(t.Generation); err != nil {
			return err
		}
		if t.Authority.Generation != e.generation {
			return policy.ErrRevoked
		}
		if err := e.policy.CheckSync(t.Authority, write); err != nil {
			return err
		}
		switch ctx.Err() {
		case context.DeadlineExceeded:
			return protocol.Code("ERR_TIMEOUT")
		case context.Canceled:
			return protocol.Code("ERR_CANCELLED")
		}
		return nil
	}
}

func overlap(a, b []ports.Identity) bool {
	return slices.Contains(a, b[len(b)-1]) || slices.Contains(b, a[len(a)-1])
}

func (e *Engine) acquire(base string, write bool, check check) (*lease, error) {
	if err := check(); err != nil {
		return nil, err
	}
	access := pathguard.Read
	if write {
		access = pathguard.Sync
	}
	pin, err := e.guard.Root(base, access)
	if err != nil {
		return nil, err
	}
	l := &lease{pin, pin.Chain(), write}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.fenced || e.recovering {
		pin.Close()
		if e.fenced {
			return nil, Rollback
		}
		return nil, Busy
	}
	for active := range e.active {
		if (write || active.write) && overlap(active.chain, l.chain) {
			pin.Close()
			return nil, Busy
		}
	}
	key := rootKey(base)
	for _, q := range e.isolated {
		if overlap(q.chain, l.chain) || strings.HasPrefix(key, q.base) || strings.HasPrefix(q.base, key) {
			pin.Close()
			return nil, Rollback
		}
	}
	e.active[l] = true
	return l, nil
}

func (e *Engine) release(l *lease) {
	l.root.Close()
	e.mu.Lock()
	delete(e.active, l)
	e.mu.Unlock()
}

// Source is a read-only client. The daemon independently authorizes and
// hashes the source manifest before any local data is packed for upload.
func Source(fs ports.SyncFS, p *policy.Store, private pathguard.Private) (*Engine, error) {
	gen, read, _, globs := p.FileRules()
	g, err := pathguard.New(fs, pathguard.Config{Read: read, Globs: globs, Private: private})
	if err != nil {
		return nil, err
	}
	return &Engine{fs: fs, policy: p, guard: g, generation: gen, sourceOnly: true, active: map[*lease]bool{}}, nil
}
func (e *Engine) Guard() *pathguard.Guard { return e.guard }
func (e *Engine) Healthy() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.fenced && !e.recovering && len(e.isolated) == 0
}
