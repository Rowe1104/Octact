package update

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

// A manual check waiting for A must re-evaluate ownership if B starts
// and is cancelled before A's final notification returns.
func TestCheckRechecksDiscardedOwner(t *testing.T) {
	for _, mode := range []string{"restart", "cancel", "close", "adopt"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var calls atomic.Int32
				a, b := make(chan struct{}), make(chan struct{})
				notifyA := make(chan struct{})
				m := NewManager(&testHost{system: "windows"}, "v1.0.0", t.TempDir(), func(s Status) {
					if s.Revision == 2 {
						<-notifyA
					}
				})
				m.lookup.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
					switch calls.Add(1) {
					case 1:
						<-a
					case 2:
						<-b
					}
					if r.Context().Err() != nil {
						return nil, r.Context().Err()
					}
					return latestRedirect("v1.0.0"), nil
				})
				if err := m.Automatic(t.Context(), 0); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				m.DisableAutomatic()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				result := make(chan error, 1)
				go func() { result <- m.Check(ctx) }()
				synctest.Wait()
				close(a)
				synctest.Wait()
				if err := m.Automatic(t.Context(), 0); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				if mode != "adopt" {
					m.DisableAutomatic()
				}
				close(notifyA)
				synctest.Wait()
				premature := len(result) > 0
				var closed chan error
				switch mode {
				case "cancel":
					cancel()
				case "close":
					closed = make(chan error, 1)
					go func() { closed <- m.Close(t.Context()) }()
				}
				synctest.Wait()
				close(b)
				synctest.Wait()
				if mode != "adopt" && premature {
					t.Error("manual request adopted cancelled B")
				}
				var want error
				var n int32 = 2
				switch mode {
				case "restart":
					n = 3
				case "cancel":
					want = errCancel
				case "close":
					want = errBusy
					if err := <-closed; err != nil {
						t.Fatal(err)
					}
				}
				if got := <-result; got != want || calls.Load() != n {
					t.Fatalf("manual=%v want=%v calls=%d want=%d", got, want, calls.Load(), n)
				}
				if want == nil && m.LastCheck().State != "up_to_date" {
					t.Fatalf("no fresh result: %+v", m.Status())
				}
				if want != nil && m.LastCheck().Revision != 0 {
					t.Fatal("published discarded result")
				}
			})
		})
	}
}
