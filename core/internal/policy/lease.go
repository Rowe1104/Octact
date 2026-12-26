package policy

import (
	"context"
	"time"
)

// Lease is captured at admission. Current must revalidate the authenticated
// subject, session and grant generation, including for local IPC. It must
// be concurrency-safe and nonblocking.
type Lease struct {
	Store     *Store
	Authority Authority
	Current   func() bool
}

func (l Lease) Check(method string) (*Snapshot, error) {
	if l.Store == nil || l.Current == nil {
		return nil, ErrUnavailable
	}
	if !l.Current() {
		return nil, ErrRevoked
	}
	return l.Store.ProviderSnapshot(l.Authority, method)
}

// Watch cancels blocked work on loss of authorization even when the runtime
// cancellation hook fails. The action itself still needs a synchronous check.
// Stop joins the monitor before callers release their admission state.
func (l Lease) Watch(ctx context.Context, method string, fence func() error) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				err := fence()
				if err == nil {
					_, err = l.Check(method)
				}
				if err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	return ctx, func() { cancel(nil); <-done }
}
