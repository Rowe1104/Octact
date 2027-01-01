//go:build !octact_native

package transport

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	et "github.com/easytier/easytier/easytier-go"
	api "github.com/easytier/easytier/easytier-go/proto/api/instance"
	"github.com/easytier/easytier/easytier-go/proto/common"
	dns "golang.org/x/net/dns/dnsmessage"
)

type sentinelNetwork struct{ calls atomic.Int32 }

func (n *sentinelNetwork) DialPhysical(context.Context, netip.AddrPort) (net.Conn, error) {
	n.calls.Add(1)
	return nil, net.ErrClosed
}

func (*sentinelNetwork) ListenPhysical(context.Context, netip.Addr, uint16) (*net.UDPConn, error) {
	return nil, net.ErrClosed
}

func (*sentinelNetwork) WatchNetwork(context.Context, func()) error { return net.ErrClosed }

func TestNoProxyOrPrivateDNS(t *testing.T) {
	s, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		t.Setenv(k, "http://"+s.Addr().String())
	}
	n := new(sentinelNetwork)
	for _, host := range []string{"internal", "host.local", "octact://connect", "stun.miwifi.com.internal", "198.19.255.255"} {
		if _, err := ResolvePublic(t.Context(), n, host, false); err == nil {
			t.Fatal(host)
		}
	}
	if n.calls.Load() != 0 {
		t.Fatal("private DNS request")
	}
	_, _ = ResolvePublic(t.Context(), n, "stun.miwifi.com", false)
	if n.calls.Load() != 2 {
		t.Fatal("unexpected resolver count", n.calls.Load())
	}
	s.(*net.TCPListener).SetDeadline(time.Now().Add(50 * time.Millisecond))
	if c, err := s.Accept(); err == nil {
		c.Close()
		t.Fatal("proxy received a request")
	}
	for _, ip := range []string{"198.18.0.0", "198.19.255.255", "::ffff:198.18.3.1", "100.64.2.1", "192.168.1.1", "127.0.0.1", "fe80::1"} {
		if publicAddress(netip.MustParseAddr(ip)) {
			t.Fatal(ip)
		}
	}
}

func TestBoundedAnswers(t *testing.T) {
	q := dns.Question{Name: dns.MustNewName("stun.miwifi.com."), Type: dns.TypeA, Class: dns.ClassINET}
	m := dns.Message{Header: dns.Header{Response: true}, Questions: []dns.Question{q}}
	for _, addr := range [][4]byte{{198, 18, 1, 1}, {10, 0, 0, 1}, {1, 1, 1, 1}} {
		m.Answers = append(m.Answers, dns.Resource{Header: dns.ResourceHeader{Name: q.Name, Class: q.Class}, Body: &dns.AResource{A: addr}})
	}
	b, _ := m.Pack()
	ips := publicAnswers(b, q)
	if len(ips) != 1 || ips[0].String() != "1.1.1.1" {
		t.Fatal(ips)
	}
	b[0] = 1
	if len(publicAnswers(b, q)) != 0 {
		t.Fatal("bad transaction")
	}
}

func TestPrivatePairScope(t *testing.T) {
	s := mappedSocket{subnet: netip.MustParsePrefix("192.168.4.1/24")}
	for raw, want := range map[string]bool{"192.168.4.2:54321": true, "192.168.3.2:54321": false, "192.168.4.1:54321": false, "192.168.4.0:54321": false, "192.168.4.255:54321": false, "192.168.4.2:53": false, "198.18.0.1:54321": false, "8.8.8.8:54321": false} {
		if s.allows(netip.MustParseAddrPort(raw), netip.Addr{}) != want {
			t.Error(raw)
		}
	}
}

func TestBindingValidation(t *testing.T) {
	cookie := []byte{0x21, 0x12, 0xa4, 0x42, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	raw := append([]byte{1, 1, 0, 12}, cookie...)
	raw = append(raw, 0, 32, 0, 8, 0, 1, 0, 0, 0, 0, 0, 0)
	binary.BigEndian.PutUint16(raw[26:], uint16(5000)^0x2112)
	for i, v := range []byte{8, 8, 4, 4} {
		raw[28+i] = v ^ cookie[i]
	}
	if got := mappedAddress(raw, cookie); got.String() != "8.8.4.4:5000" {
		t.Fatal(got)
	}
	for i := range raw {
		if mappedAddress(raw[:i], cookie).IsValid() {
			t.Fatal("truncated")
		}
	}
	if mappedAddress(raw, bytes.Repeat([]byte{3}, 16)).IsValid() {
		t.Fatal("transaction")
	}
}

func TestRelayDecisions(t *testing.T) {
	dst := netip.MustParseAddr("10.1.2.3")
	peer := &et.Route{Cost: 2, PeerId: 3, NextHopPeerId: 2, Ipv4Addr: &common.Ipv4Inet{Address: &common.Ipv4Addr{Addr: 0x0a010203}}}
	bad := &et.Route{Cost: 1, PeerId: 1, FeatureFlag: &common.PeerFeatureFlag{AvoidRelayData: true}}
	good := &et.Route{Cost: 1, PeerId: 2}
	routes := []*et.Route{bad, good, peer}
	if hop, blocked := nextRelay(routes, dst); hop != 2 || blocked {
		t.Fatal("unrelated route")
	}
	peer.NextHopPeerId = 1
	if _, blocked := nextRelay(routes, dst); !blocked {
		t.Fatal("avoid")
	}
	peers := []*et.PeerInfo{{PeerId: 2, Conns: []*api.PeerConnInfo{{Stats: &api.PeerConnStats{}, LossRate: .5}}}}
	if !relayLoss(peers, 2) || relayLoss(peers, 1) {
		t.Fatal("loss")
	}
}

func TestRelayRaceClosesLoser(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c2.Close()
	ready := make(chan struct{})
	c, err := raceTCP(t.Context(), func(ctx context.Context) (net.Conn, error) { <-ctx.Done(); close(ready); return nil, ctx.Err() }, func(context.Context) (net.Conn, error) { return c1, nil })
	if err != nil || c != c1 {
		t.Fatal(err)
	}
	c.Close()
	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("cancellation")
	}
	_, err = raceTCP(t.Context(), func(context.Context) (net.Conn, error) { return nil, net.ErrClosed }, func(context.Context) (net.Conn, error) { return nil, context.Canceled })
	if !errors.Is(err, net.ErrClosed) || !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
