package latch

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"sync"
	"time"

	"octact/core/internal/protocol"
)

// Principal must be an immutable, comparable session pointer. Quotas span
// sessions. Ownership requires pointer equality even for the same subject.
type Principal interface {
	Subject() string
	OwnerDone() <-chan struct{}
	Revoked() <-chan struct{}
	Active() error
	Signals() (<-chan struct{}, <-chan struct{}, <-chan struct{})
}

type Resource interface {
	// Exited can be nil for a resource retained until explicit close or expiry.
	Exited() <-chan struct{}
	Close() error
}

// Leases belongs to a single provider instance. Keep a quota slot until
// shutdown is confirmed. No native operation runs under the registry lock.
type Leases[T Resource] struct {
	Max            int
	Idle, Lifetime time.Duration
	Alarm          func(string)
	mu             sync.Mutex
	entries        map[string]*Lease[T]
	workers        sync.WaitGroup
}

type Lease[T Resource] struct {
	ID             string
	Value          T
	Owner          Principal
	group          *Leases[T]
	ctx            context.Context
	cancel         context.CancelFunc
	deadline, idle time.Time
	ready          bool
	done           chan struct{}
	err            error
	release        func()
}

func (l *Lease[T]) Context() context.Context { return l.ctx }

func (g *Leases[T]) Open(ctx context.Context, owner Principal, start func(*Lease[T]) (T, error)) (*Lease[T], error) {
	if err := owner.Active(); err != nil {
		return nil, err
	}
	if err := protocol.ContextError(ctx.Err()); err != nil {
		return nil, err
	}
	if g.Alarm == nil {
		return nil, unavailable
	}
	g.mu.Lock()
	if g.entries == nil {
		g.entries = make(map[string]*Lease[T])
	}
	count := 0
	for _, l := range g.entries {
		if l.Owner.Subject() == owner.Subject() {
			count++
		}
	}
	if count >= g.Max {
		g.mu.Unlock()
		return nil, protocol.ErrLimit
	}
	var token [24]byte
	rand.Read(token[:])
	life, cancel := context.WithCancel(context.Background())
	now := time.Now()
	l := &Lease[T]{ID: base64.RawURLEncoding.EncodeToString(token[:]), Owner: owner, group: g, ctx: life, cancel: cancel, deadline: now.Add(g.Lifetime), idle: now.Add(g.Idle), done: make(chan struct{})}
	g.entries[l.ID] = l
	g.mu.Unlock()
	var err error
	l.Value, err = start(l)
	if err != nil {
		cancel()
		g.mu.Lock()
		delete(g.entries, l.ID)
		g.mu.Unlock()
		return nil, err
	}
	g.mu.Lock()
	err = l.check(false)
	if err == nil {
		err = protocol.ContextError(ctx.Err())
	}
	l.ready = err == nil
	g.mu.Unlock()
	if hold, ok := ctx.Value(activityKey{}).(func() func()); ok {
		l.release = hold()
	}
	g.workers.Go(l.watch)
	if err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func (l *Lease[T]) check(touch bool) error {
	now := time.Now()
	if l.ctx.Err() != nil || !now.Before(l.deadline) || l.group.Idle > 0 && !now.Before(l.idle) {
		return unavailable
	}
	if err := l.Owner.Active(); err != nil {
		return err
	}
	if touch {
		l.idle = now.Add(l.group.Idle)
	}
	return nil
}

func (l *Lease[T]) Check(touch bool) error {
	l.group.mu.Lock()
	defer l.group.mu.Unlock()
	return l.check(touch)
}

func (g *Leases[T]) Lookup(owner Principal, id string) (*Lease[T], error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	l := g.entries[id]
	if l == nil || !l.ready || l.check(false) != nil {
		return nil, unavailable
	}
	if l.Owner != owner {
		return nil, protocol.Code("ERR_SCOPE_DENIED")
	}
	return l, nil
}

func (g *Leases[T]) List(owner Principal) []*Lease[T] {
	g.mu.Lock()
	defer g.mu.Unlock()
	var all []*Lease[T]
	for _, l := range g.entries {
		if l.ready && l.Owner == owner && l.check(false) == nil {
			all = append(all, l)
		}
	}
	return all
}

func (l *Lease[T]) watch() {
	connection, stop, changed := l.Owner.Signals()
	g := l.group
	for {
		g.mu.Lock()
		end := l.deadline
		if g.Idle > 0 && l.idle.Before(end) {
			end = l.idle
		}
		g.mu.Unlock()
		timer := time.NewTimer(time.Until(end))
		select {
		case <-connection:
		case <-l.Owner.OwnerDone():
		case <-l.Owner.Revoked():
		case <-stop:
		case <-changed:
		case <-l.ctx.Done():
		case <-l.Value.Exited():
		case <-timer.C:
			if l.Check(false) == nil {
				continue
			}
		}
		timer.Stop()
		break
	}
	l.cancel()
	if l.Value.Close() != nil {
		l.err = failure
		// Quarantine this slot until local reconciliation. A cancelled
		// handle cannot be used again or replaced to evade the quota.
		g.Alarm(l.ID)
	} else {
		g.mu.Lock()
		delete(g.entries, l.ID)
		g.mu.Unlock()
	}
	if l.release != nil {
		l.release()
	}
	close(l.done)
}

// CloseContext bounds the caller's wait. Cancellation does not turn a
// pending cleanup into success and never stops its verification.
func (l *Lease[T]) CloseContext(ctx context.Context) error {
	l.cancel()
	select {
	case <-ctx.Done():
		return protocol.ContextError(ctx.Err())
	case <-l.done:
		return l.err
	}
}

func (l *Lease[T]) Close() error {
	l.cancel()
	<-l.done
	return l.err
}

// Wait is called after dispatch has stopped and all owners have been cancelled.
func (g *Leases[T]) Wait() { g.workers.Wait() }

type activityKey struct{}

// WithActivity extends a visible controlled interval through resource cleanup.
func WithActivity(ctx context.Context, hold func() func()) context.Context {
	return context.WithValue(ctx, activityKey{}, hold)
}
