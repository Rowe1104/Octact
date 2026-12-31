package direct

import (
	"context"
	"errors"
	"testing"
	"time"

	"octact/core/internal/protocol"
)

func await[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(3 * time.Second):
		t.Fatal("operation did not complete")
		panic("unreachable")
	}
}

func TestLifecycle(t *testing.T) {
	a, b := identity(t, "发起端"), identity(t, "另一端")
	for _, network := range []string{"tcp", "quic"} {
		for _, mode := range []string{"drain", "force", "cancel", "deadline"} {
			t.Run(network+"/"+mode, func(t *testing.T) {
				started, release := make(chan struct{}), make(chan struct{})
				s, target := serve(t, network, loop4, b, a, func(ctx context.Context) (protocol.PeerStatus, error) {
					close(started)
					select {
					case <-release:
						return snapshot(b), nil
					case <-ctx.Done():
						return protocol.PeerStatus{}, ctx.Err()
					}
				})
				ctx, cancel := context.WithCancel(t.Context())
				if mode == "deadline" {
					cancel()
					ctx, cancel = context.WithTimeout(t.Context(), 500*time.Millisecond)
				}
				defer cancel()
				done := make(chan error, 1)
				go func() {
					got, err := Probe(ctx, a, target)
					if err == nil && got.Status != snapshot(b) {
						err = errors.New("incomplete status")
					}
					done <- err
				}()
				await(t, started)
				switch mode {
				case "drain":
					stopped := make(chan error, 1)
					go func() { stopped <- s.Shutdown(t.Context()) }()
					// Wait for listener closure before releasing the in-flight response.
					s.stop()
					close(release)
					if err := await(t, done); err != nil {
						t.Fatal(err)
					}
					if err := await(t, stopped); err != nil {
						t.Fatal(err)
					}
				case "force":
					short, end := context.WithTimeout(t.Context(), 50*time.Millisecond)
					defer end()
					if err := s.Shutdown(short); !errors.Is(err, context.DeadlineExceeded) {
						t.Fatal("shutdown deadline", err)
					}
					if err := await(t, done); err == nil {
						t.Fatal("interrupted operation reported success")
					}
				case "cancel", "deadline":
					if mode == "cancel" {
						cancel()
					}
					err := await(t, done)
					close(release)
					if ctx.Err() == nil || !errors.Is(err, ctx.Err()) {
						t.Fatal("operation did not honor context", err)
					}
				}
			})
		}
	}
}
