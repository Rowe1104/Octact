package node

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"

	"octact/core/internal/localapi"
)

// Keep the generic PacketConn path on all platforms. Exposing ReadMsgUDP or
// WriteMsgUDP would let quic-go bypass the loopback address translation.
type testDatagram interface {
	net.PacketConn
	SetReadBuffer(int) error
	SetWriteBuffer(int) error
}

// Translate the addresses seen by quic-go, never the actual destination.
// Only the two loopback sockets can exchange datagrams.
type testPacketConn struct {
	testDatagram
	local, peer, loop net.Addr
}

func (c testPacketConn) LocalAddr() net.Addr { return c.local }
func (c testPacketConn) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, from, err := c.testDatagram.ReadFrom(b)
		if err != nil {
			return 0, nil, err
		}
		if from.String() == c.loop.String() {
			return n, c.peer, nil
		}
	}
}
func (c testPacketConn) WriteTo(b []byte, to net.Addr) (int, error) {
	if to.String() != c.peer.String() {
		return 0, net.ErrClosed
	}
	return c.testDatagram.WriteTo(b, c.loop)
}

// Each side must pass its own status/credential check before it can issue
// requests. Use the same QUIC connection in both directions.
func testDuplex(t *testing.T, a, b *Engine, left, right testFlow) (*peerClient, *peerClient) {
	t.Helper()
	pair := func(x, y *Engine) *peerClient {
		if _, err := x.store.AddCode(y.store.Settings().Code(y.addr), "lab"); err != nil {
			t.Fatal(err)
		}
		h, _ := x.store.Find("lab")
		return x.getPeerClient(h)
	}
	forward, reverse := pair(a, b), pair(b, a)
	socket := func() *net.UDPConn {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	ca, cb := socket(), socket()
	server := testPacketConn{cb, net.UDPAddrFromAddrPort(right.local), net.UDPAddrFromAddrPort(right.peer), ca.LocalAddr()}
	client := testPacketConn{ca, net.UDPAddrFromAddrPort(left.local), net.UDPAddrFromAddrPort(left.peer), cb.LocalAddr()}
	listener, err := quic.Listen(server, directTLS(b.store.Certificate(), reverse.host.NodeID), directConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	out, err := quic.Dial(ctx, client, client.peer, directTLS(a.store.Certificate(), forward.host.NodeID), directConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { out.CloseWithError(0, "done") })
	in, err := listener.Accept(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.CloseWithError(0, "done") })
	go a.acceptDirect(out, forward.host.NodeID)
	go b.acceptDirect(in, reverse.host.NodeID)
	if !forward.promote(ctx, &directSession{conn: out, duplex: true}, false) || !reverse.promote(ctx, &directSession{conn: in, duplex: true}, true) {
		t.Fatal("duplex authentication failed")
	}
	return forward, reverse
}

type testFlow struct {
	local, peer netip.AddrPort
	hop         netip.Addr
}

func TestConnectionQUICStatus(t *testing.T) {
	if NativeOnly {
		t.Skip("legacy QUIC upgrade is excluded from octact_native")
	}
	flow := func(local, peer, hop string) testFlow {
		return testFlow{netip.MustParseAddrPort(local), netip.MustParseAddrPort(peer), netip.MustParseAddr(hop)}
	}
	for _, tc := range []struct {
		scope       string
		left, right testFlow
	}{
		{"lan", flow("192.168.3.6:3456", "192.168.3.9:4433", "0.0.0.0"), flow("192.168.3.9:4433", "192.168.3.6:3456", "0.0.0.0")},
		// Each side sees the other side's mapped address.
		{"wan", flow("192.168.3.6:3456", "8.8.8.8:4433", "192.168.3.1"), flow("10.1.2.7:4433", "1.1.1.1:3456", "10.1.2.1")},
		{"unknown", flow("0.0.0.0:3456", "8.8.8.8:4433", "192.168.3.1"), flow("0.0.0.0:4433", "1.1.1.1:3456", "10.1.2.1")},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			var virtual, blocked atomic.Bool
			release := make(chan struct{})
			entered := make(chan struct{}, 4)
			defer close(release)
			host := func(f testFlow) routeFixture {
				return routeFixture{lookup: func(l, r netip.AddrPort, udp bool) (netip.Prefix, netip.Addr) {
					if !udp || l != f.local || r != f.peer || f.local.Addr().IsUnspecified() {
						t.Error("unexpected route lookup")
					}
					if virtual.Load() {
						return netip.Prefix{}, netip.Addr{}
					}
					if blocked.Load() {
						select {
						case entered <- struct{}{}:
						default:
						}
						<-release
					}
					return netip.PrefixFrom(l.Addr(), 24), f.hop
				}}
			}
			a, api, _ := launchWithHost(t, host(tc.left))
			b, back, _ := launchWithHost(t, host(tc.right))
			forward, reverse := testDuplex(t, a, b, tc.left, tc.right)
			checkQUICRefresh(t, api, tc.scope, 16)
			checkQUICRefresh(t, back, tc.scope, 16)
			if tc.scope == "unknown" {
				return
			}
			// A valid stream belonging to a different session must not contribute.
			forward.mu.Lock()
			stream := &directStream{session: forward.session.conn}
			forward.mu.Unlock()
			if got := a.observeConnection(direct, stream).result(reverse); got != (connectionInfo{"unknown", "unknown"}) {
				t.Fatal(got)
			}
			virtual.Store(true)
			checkQUICRefresh(t, api, "unknown", 3)
			virtual.Store(false)
			checkQUICRefresh(t, api, tc.scope, 4)
			// Hold the route result past the response. The same session's previous
			// positive sample must not hide missing evidence or block either API.
			blocked.Store(true)
			checkQUICRefresh(t, api, "unknown", 2)
			select {
			case <-entered:
			case <-time.After(time.Second):
				t.Fatal("no route lookup while refreshing")
			}
		})
	}
}

func checkQUICRefresh(t *testing.T, rt localapi.Runtime, want string, rounds int) {
	t.Helper()
	for _, method := range []string{"host_status", "hosts_list"} {
		matched, zero := 0, 0
		for range rounds {
			args := json.RawMessage(`{"host":"lab"}`)
			if method == "hosts_list" {
				args = json.RawMessage(`{"ping":true}`)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			raw, err := rt.Call(ctx, "ui", method, args)
			cancel()
			if err != nil {
				t.Fatal(err)
			}
			var st Status
			if method == "hosts_list" {
				var items []Status
				if err = json.Unmarshal(raw, &items); err != nil || len(items) != 2 {
					t.Fatal("bad list")
				}
				st = items[1]
			} else if err = json.Unmarshal(raw, &st); err != nil {
				t.Fatal(err)
			}
			if st.Connection != "quic" || st.TransportProtocol != "quic" || st.Latency == nil || st.NetworkScope != want && st.NetworkScope != "unknown" {
				t.Fatalf("unexpected %s response: %s %+v", method, st.Connection, st.connectionInfo)
			}
			if st.NetworkScope == want {
				matched++
			}
			if *st.Latency == 0 {
				zero++
			}
		}
		t.Logf("%s want=%s matched=%d/%d zero-ms=%d", method, want, matched, rounds, zero)
		// A late observation may be unknown even on a healthy path.
		if matched*4 < rounds*3 {
			t.Fatal("unstable connection observations")
		}
	}
}
