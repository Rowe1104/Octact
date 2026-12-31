package node

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
	native "octact/core/internal/transport/direct"
)

// Exercise the actual v2 status collector without Start, local API, route
// discovery, or any mesh instance. Only platform counters use the test host.
func statusNode(t testing.TB, name string) *Engine {
	t.Helper()
	e := New(fixture{}, t.TempDir(), "v2-test")
	store, err := config.Open(e.native, e.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Update(func(c *config.Settings) {
		c.EasyTierEnabled = false
		c.RelayPeers = nil
		c.Name = name
	}); err != nil {
		t.Fatal(err)
	}
	e.store = store
	return e
}

func nativeProbe(t testing.TB, transport, bind string) func() {
	t.Helper()
	a, b := statusNode(t, "发起机 ✨"), statusNode(t, "目标机 ∆")
	want, err := b.localStatus()
	if err != nil {
		t.Fatal(err)
	}
	s, err := native.Listen(transport, netip.MustParseAddrPort(bind), b.store, a.store.Settings().NodeID,
		func(context.Context) (protocol.PeerStatus, error) {
			status, err := b.localStatus()
			return status.peerStatus, err
		})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	target := native.Target{NodeID: want.NodeID, Token: b.store.Settings().Token}
	if transport == "tcp" {
		target.TCP = s.Addr()
	} else {
		target.QUIC = s.Addr()
	}
	return func() {
		got, err := native.Probe(t.Context(), a.store, target)
		if err != nil || got.Status != want.peerStatus || got.Remote != s.Addr() || got.Transport != transport {
			t.Fatalf("cold %s status did not match local snapshot: %v", transport, err)
		}
	}
}

func TestNativeStatus(t *testing.T) {
	for _, bind := range []string{"127.0.0.1:0", "[::1]:0"} {
		for _, transport := range []string{"tcp", "quic"} {
			t.Run(transport+"/"+bind, func(t *testing.T) { nativeProbe(t, transport, bind)() })
		}
	}
}

// Each iteration includes a new connection, TLS, GET, status collection,
// response verification and close. Setup, key generation and bind are excluded.
func BenchmarkNativeStatus(b *testing.B) {
	for _, bind := range []string{"127.0.0.1:0", "[::1]:0"} {
		for _, transport := range []string{"tcp", "quic"} {
			b.Run(transport+"/"+bind, func(b *testing.B) {
				probe := nativeProbe(b, transport, bind)
				var samples []int64
				for b.Loop() {
					start := time.Now()
					probe()
					if len(samples) < 1000 {
						samples = append(samples, time.Since(start).Nanoseconds())
					}
				}
				b.Logf("elapsed_ns=%v", samples)
			})
		}
	}
}
