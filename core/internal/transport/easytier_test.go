//go:build octact_easytier

package transport

import (
	"context"
	"crypto/rand"
	"io"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	et "github.com/easytier/easytier/easytier-go"
	"github.com/easytier/easytier/easytier-go/platform"
)

func TestSocketBoundary(t *testing.T) {
	ip := netip.MustParseAddr("127.0.0.1")
	s := sockets{[]netip.Addr{ip}}
	for _, purpose := range []platform.TCPConnectPurpose{platform.TCPConnectProxyNAT, platform.TCPConnectPortForward, platform.TCPConnectSocks5, platform.TCPConnectDataPlane} {
		if _, err := s.ConnectTCP(t.Context(), platform.TCPConnectOptions{Purpose: purpose, RemoteAddr: net.TCPAddrFromAddrPort(netip.AddrPortFrom(ip, 11010))}); err != net.ErrClosed {
			t.Fatal(purpose)
		}
	}
	if _, err := s.BindUDP(t.Context(), platform.UDPBindOptions{Purpose: platform.UDPBindProxyNAT}); err != net.ErrClosed {
		t.Fatal("host proxy")
	}
	for _, v := range []string{"127.0.0.1", "::1", "10.0.0.1", "169.254.169.254", "100.64.0.1", "0.0.0.0"} {
		if publicUnderlay(netip.MustParseAddr(v)) {
			t.Fatal(v)
		}
	}
	// Warm the process-wide compiler cache before measuring route discovery.
	// Instrumented builds can spend tens of seconds compiling the WASM.
	host, err := et.New(t.Context(), et.Options{})
	if err != nil {
		t.Fatal("embedded core unavailable")
	}
	if host.Close(t.Context()) != nil {
		t.Fatal("compiler host not closed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if n, err := launchOverlay(ctx, [32]byte{}, true, nil, 0); err != OverlayUnreachable {
		if n != nil {
			n.Close()
		}
		t.Fatalf("offline: %v", err)
	}
}

func TestPublicOverlay(t *testing.T) {
	if os.Getenv("OCTACT_TEST_PUBLIC") != "1" {
		t.Skip("opt in to public EasyTier with disposable nodes")
	}
	var seed [32]byte
	rand.Read(seed[:])
	a, e := OpenOverlay(t.Context(), seed, true)
	if e != nil {
		t.Fatal("share", e)
	}
	defer a.Close()
	l, e := a.Listen()
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	b, e := OpenOverlay(t.Context(), seed, false)
	if e != nil {
		t.Fatal("join", e)
	}
	defer b.Close()
	c, e := b.Dial(t.Context())
	if e != nil {
		t.Fatal("dial", e)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, e = c.Write([]byte("octact")); e != nil {
		t.Fatal("send")
	}
	d, e := l.Accept()
	if e != nil {
		t.Fatal("accept")
	}
	defer d.Close()
	d.SetDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 6)
	if _, e = io.ReadFull(d, buf); e != nil || string(buf) != "octact" {
		t.Fatal("read")
	}
	rs, _ := b.(*network).node.ListRoute(t.Context())
	for _, r := range rs {
		if r.GetIpv4Addr().GetAddress().GetAddr() == serverIP {
			t.Logf("data received; cost=%d nextHopIsTarget=%t", r.Cost, r.NextHopPeerId == r.PeerId)
		}
	}
}

func TestOverlayPathEvidence(t *testing.T) {
	for _, tc := range []struct {
		cost      int32
		next, udp bool
		want      string
	}{
		{1, true, true, "udp"}, {2, false, false, "relay"}, {1, true, false, "unknown"}, {2, true, true, "unknown"}, {0, false, false, "unknown"}, {1, false, true, "unknown"},
	} {
		if got := routePath(tc.cost, tc.next, tc.udp); got != tc.want {
			t.Fatal(tc, got)
		}
	}
	d := dns{&events{}}
	if _, err := d.LookupIP(t.Context(), platform.DNSQuery{Host: "not-authorized.invalid"}); err != net.ErrClosed || d.events.queries.Load() != 0 {
		t.Fatal("untrusted resolver")
	}
}

func TestBootstrapInParallel(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	started := make(chan struct{})
	trials := 0
	ip := netip.MustParseAddr("203.0.113.7")
	peers := resolvePeers(ctx, func(ctx context.Context, network, host string) ([]netip.Addr, error) {
		if host == "225284.xyz" {
			select {
			case <-started:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return []netip.Addr{netip.MustParseAddr("127.0.0.1"), ip}, nil
		}
		trials++
		if trials == 1 {
			close(started)
		}
		return nil, net.ErrClosed
	})
	if trials != 2 || len(peers) != 1 || peers[0] != ip {
		t.Fatal("fallback", trials, peers)
	}
}

func TestBindingEvidence(t *testing.T) {
	now := time.Now()
	b := []byte{0, 1, 0, 0, 0x21, 0x12, 0xa4, 0x42, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	if !stunBinding(b, false) || stunBinding(b, true) {
		t.Fatal("request classification")
	}
	var stats bindingStats
	stats.record(b, false, now)
	stats.record(b, false, now)
	b[0], b[3] = 1, 12
	b = append(b, 0, 32, 0, 8, 0, 1, 0, 0, 0, 0, 0, 0)
	if !stunBinding(b, true) || stunBinding(b[:len(b)-1], true) {
		t.Fatal("response classification")
	}
	b[9]++
	stats.record(b, true, now)
	if _, responses, _ := stats.counts(now); responses != 0 {
		t.Fatal("foreign transaction")
	}
	b[9]--
	stats.record(b, true, now)
	stats.record(b, true, now)
	b[9]++
	stats.record(b, false, now)
	stats.record(b, true, now.Add(5*time.Second))
	if n, r, x := stats.counts(now.Add(6 * time.Second)); n != 2 || r != 1 || x != 1 {
		t.Fatal(n, r, x)
	}
}

func TestRelayRouteConvergence(t *testing.T) {
	var sample routeSample
	a := &et.Route{PeerId: 3, NextHopPeerId: 4, Cost: 2}
	b := &et.Route{PeerId: 3, NextHopPeerId: 5, Cost: 2}
	if sample.ready(a) || sample.ready(b) || sample.ready(nil) || sample.ready(b) || !sample.ready(b) {
		t.Fatal("stale, lost or stable route")
	}
	var direct routeSample
	if !direct.ready(&et.Route{PeerId: 3, NextHopPeerId: 3, Cost: 1}) {
		t.Fatal("direct path delayed")
	}
}

func TestMissingOrInvalidRouteNeverReady(t *testing.T) {
	for _, r := range []*et.Route{
		nil, {PeerId: 3, NextHopPeerId: 4, Cost: 0}, {PeerId: 3, NextHopPeerId: 4, Cost: -1},
		{PeerId: 3, Cost: 2}, {NextHopPeerId: 3, Cost: 2}, {PeerId: 3, NextHopPeerId: 3, Cost: 2}, {PeerId: 3, NextHopPeerId: 4, Cost: 1},
	} {
		var s routeSample
		if validRoute(r) || s.ready(r) || s.ready(r) {
			t.Fatal("invalid route accepted")
		}
	}
}
