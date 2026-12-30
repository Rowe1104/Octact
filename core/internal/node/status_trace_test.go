package node

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/statusdiag"
)

func TestStatusTraceRetainsAuthenticationAndCancellation(t *testing.T) {
	for _, flag := range []string{"0", "1"} {
		t.Run(flag, func(t *testing.T) {
			t.Setenv("OCTACT_TRACE_STATUS", flag)
			defer statusdiag.Drain()
			e, h, dial := statusFixture(t)
			var count atomic.Int32
			e.dialer.MeshDial = func(ctx context.Context, target config.Host) (net.Conn, error) {
				count.Add(1)
				if (statusdiag.From(ctx) != nil) != (flag == "1") {
					t.Error("trace context mismatch")
				}
				return dial(ctx, target)
			}
			call := func(ctx context.Context) error {
				_, err := e.dispatch(ctx, "mcp", "host_status", []byte(`{"host":"lab"}`))
				return err
			}
			if err := call(t.Context()); err != nil || count.Load() != 1 {
				t.Fatal("status", err, count.Load())
			}
			h.Token = config.Secret()
			if err := e.store.Put(h); err != nil {
				t.Fatal(err)
			}
			if err := call(t.Context()); err != errAuth || count.Load() != 2 {
				t.Fatal("authentication", err, count.Load())
			}
			e.clearPeerPools()
			started, exited := make(chan struct{}), make(chan struct{})
			e.dialer.MeshDial = func(ctx context.Context, _ config.Host) (net.Conn, error) {
				close(started)
				defer close(exited)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- call(ctx) }()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("dial not started")
			}
			cancel()
			select {
			case err := <-done:
				if err != errOffline {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("status blocked")
			}
			select {
			case <-exited:
			case <-time.After(3 * time.Second):
				t.Fatal("dial outlived cancellation")
			}
		})
	}
}
