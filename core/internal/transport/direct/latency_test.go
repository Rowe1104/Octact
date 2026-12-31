package direct

import (
	"context"
	"crypto/tls"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

type probeTimes struct {
	Connect, Query, Probe time.Duration
}

// One cold Probe for the public API total, then a separate cold connection
// split at the channel boundary. No production clocks or instrumentation.
func sampleCold(t *testing.T, local *config.Store, target Target, want protocol.PeerStatus) probeTimes {
	t.Helper()
	network, addr := "tcp", target.TCP
	if target.QUIC.IsValid() {
		network, addr = "quic", target.QUIC
	}
	if family(addr.Addr()) == "" || addr.Port() == 0 || target.TCP.IsValid() == target.QUIC.IsValid() {
		t.Fatal("expected a single loopback endpoint")
	}
	expected := Result{Status: want, Transport: network, Remote: addr}
	start := time.Now()
	got, err := Probe(t.Context(), local, target)
	total := time.Since(start)
	if err != nil || got != expected {
		t.Fatal("cold probe failed validation")
	}

	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	start = time.Now()
	conf := pinned(local.Certificate(), target.NodeID)
	var ch channel
	if network == "quic" {
		conn, closeConn, err := udpListener(listenUDP).dial(ctx, addr, conf)
		if err != nil {
			t.Fatal("QUIC dial")
		}
		defer closeConn()
		stream, err := conn.OpenStreamSync(ctx)
		if err != nil {
			t.Fatal("QUIC stream")
		}
		defer stream.Close()
		ch = stream
	} else {
		bind := net.TCPAddrFromAddrPort(netip.AddrPortFrom(addr.Addr(), 0))
		d := tls.Dialer{Config: conf, NetDialer: &net.Dialer{LocalAddr: bind}}
		conn, err := d.DialContext(ctx, "tcp"+family(addr.Addr()), addr.String())
		if err != nil {
			t.Fatal("TLS dial")
		}
		defer conn.Close()
		ch = conn
	}
	ready := time.Now()
	got, err = exchange(ctx, ch, local, target, network, addr)
	query := time.Since(ready)
	if err != nil || got != expected {
		t.Fatal("timed exchange failed validation")
	}
	return probeTimes{Connect: ready.Sub(start), Query: query, Probe: total}
}

// Opt in with OCTACT_DIRECT_SAMPLES=1 and -v. Each sample uses new sockets.
// Alternate the order to avoid always measuring one topology first.
func TestMultiprocessLatency(t *testing.T) {
	if os.Getenv("OCTACT_DIRECT_SAMPLES") != "1" {
		t.Skip("set OCTACT_DIRECT_SAMPLES=1 to collect cold timings")
	}
	directCases(t, func(t *testing.T, network string, ip netip.Addr) {
		a := startChild(t, t.TempDir(), "A 主控", network, ip)
		b := startChild(t, t.TempDir(), "B 雪❄", network, ip)
		l := listenFor(a, b, network, ip)
		l.pair()

		local, remote := identity(t, a.info.Status.Name), identity(t, b.info.Status.Name)
		_, target := serve(t, network, ip, remote, local, func(context.Context) (protocol.PeerStatus, error) {
			return processStatus(remote), nil
		})
		for i := range 100 {
			for j := range 2 {
				mode := "same"
				var p probeTimes
				if (i+j)%2 == 0 {
					p = sampleCold(t, local, target, processStatus(remote))
				} else {
					mode = "separate"
					p = a.call(processCommand{Op: "sample", Peer: b.info.Status.NodeID, Want: b.info.Status}).Times
				}
				if p.Connect <= 0 || p.Query <= 0 || p.Probe <= 0 {
					t.Fatal("missing timing")
				}
				t.Logf("sample path=%s%s mode=%s i=%d connect_ns=%d query_ns=%d probe_ns=%d",
					network, family(ip), mode, i, p.Connect, p.Query, p.Probe)
			}
		}
		b.stop()
		a.stop()
	})
}
