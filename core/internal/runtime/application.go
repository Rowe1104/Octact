package runtime

import (
	"context"
	"sync"
	"time"
)

// Applications is local to the owning desktop and its daemon. Notifications
// only wake an authenticated snapshot read. They cannot approve a peer.
type Applications struct {
	mu       sync.Mutex
	wake     chan struct{}
	current  *approvalTiming
	signaled bool
	id       string
	received time.Time
}

func (d *daemon) ApplicationReady(id string) {
	v := d.view.Load()
	a := d.Applications
	if v == nil || v.sharing == nil || v.ctx.Err() != nil || a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if v.ctx.Err() != nil {
		return
	}
	a.id, a.received, a.current = id, time.Now(), v.sharing.timing
	a.signaled = true
	if a.wake != nil {
		close(a.wake)
		a.wake = nil
	}
}
func (a *Applications) wait(ctx context.Context) bool {
	if a == nil {
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
		return false
	}
	a.mu.Lock()
	if a.signaled {
		a.signaled = false
		a.mu.Unlock()
		return true
	}
	if a.wake == nil {
		a.wake = make(chan struct{})
	}
	wake := a.wake
	a.mu.Unlock()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-wake:
		return true
	case <-ctx.Done():
		return false
	case <-timer.C:
		return false
	}
}
func (a *Applications) mark(id string, decision bool) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.current == nil || id != a.id {
		return
	}
	ms := max(int64(1), time.Since(a.received).Milliseconds())
	if decision {
		a.current.decision.Store(ms)
		a.current = nil
		a.id = ""
	} else {
		a.current.shown.CompareAndSwap(0, ms)
	}
}
