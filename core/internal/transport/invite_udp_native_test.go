//go:build octact_native

package transport

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

func TestInviteUDPBoundary(t *testing.T) {
	for _, host := range []string{"127.0.0.1:0", "[::1]:0"} {
		t.Run(host, func(t *testing.T) {
			reserve := func() *net.UDPConn {
				s, err := net.ListenPacket("udp", host)
				if err != nil {
					t.Fatal("loopback unavailable")
				}
				t.Cleanup(func() { s.Close() })
				return s.(*net.UDPConn)
			}
			local, peer, other := reserve(), reserve(), reserve()
			p, err := NewInviteUDP(local.LocalAddr().String(), peer.LocalAddr().String())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.Bind(t.Context(), nil); err != protocol.ErrUnreachable {
				t.Fatal("port substitution")
			}
			local.Close()
			s, err := p.Bind(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, ok := s.(interface {
				WriteMsgUDP([]byte, []byte, *net.UDPAddr) (int, int, error)
			}); ok {
				t.Fatal("unguarded write path")
			}
			if _, err := s.WriteTo([]byte("no"), other.LocalAddr()); err != protocol.ErrUnreachable {
				t.Fatal("wrong destination")
			}
			if _, err := other.WriteTo([]byte("wrong source"), s.LocalAddr()); err != nil {
				t.Fatal("source fixture")
			}
			if _, err := peer.WriteTo([]byte("ok"), s.LocalAddr()); err != nil {
				t.Fatal("peer fixture")
			}
			s.SetReadDeadline(time.Now().Add(time.Second))
			var buf [64]byte
			n, from, err := s.ReadFrom(buf[:])
			if err != nil || string(buf[:n]) != "ok" || !p.Matches(s.LocalAddr(), from) {
				t.Fatal("unexpected datagram")
			}
			if _, err := s.WriteTo(buf[:n], from); err != nil {
				t.Fatal(err)
			}
			peer.SetReadDeadline(time.Now().Add(time.Second))
			n, from, err = peer.ReadFrom(buf[:])
			if err != nil || string(buf[:n]) != "ok" || !p.Matches(from, peer.LocalAddr()) {
				t.Fatal("wrong source port")
			}
			other.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
			if _, _, err := other.ReadFrom(buf[:]); !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatal("unauthorized egress")
			}
		})
	}
}

func TestInviteUDPSynthetic(t *testing.T) {
	p, err := NewInviteUDP("10.0.1.1:5010", "10.0.1.2:5011")
	if err != nil {
		t.Fatal(err)
	}
	up := true
	p.links = func() ([]inviteLink, error) {
		if !up {
			return nil, nil
		}
		return []inviteLink{{net.FlagUp | net.FlagRunning, netip.MustParsePrefix("10.0.1.1/24"), 1}}, nil
	}
	local, remote := net.UDPAddrFromAddrPort(p.local), p.Peer()
	if !p.Matches(local, remote) {
		t.Fatal("valid pair")
	}
	for _, addr := range []net.Addr{nil, &net.UDPAddr{IP: remote.IP, Port: remote.Port + 65536}, &net.UDPAddr{IP: remote.IP, Port: remote.Port, Zone: "other"}, &net.UDPAddr{IP: net.IPv4(10, 0, 1, 3), Port: remote.Port}, net.TCPAddrFromAddrPort(p.remote)} {
		if p.Matches(local, addr) || p.Matches(addr, remote) {
			t.Fatal("changed address")
		}
	}
	up = false
	if p.Matches(local, remote) {
		t.Fatal("interface disappeared")
	}
}

type fakeInviteWatch struct {
	generation               uint64
	points                   int
	down, closed, invalidate bool
}

func (w *fakeInviteWatch) WatchInviteLink() (ports.InviteLinkWatch, error) { return w, nil }
func (w *fakeInviteWatch) Generation() uint64                              { return w.generation }
func (w *fakeInviteWatch) Close() error                                    { w.closed = true; return nil }
func (w *fakeInviteWatch) Active(index int, local netip.Prefix) bool {
	w.points++
	if w.invalidate {
		w.generation++
		w.invalidate = false
	}
	return !w.down && !w.closed && index == 1 && local.IsValid()
}

type syntheticInviteSocket struct {
	net.PacketConn
	local, remote net.Addr
	writes        int
}

func (s *syntheticInviteSocket) LocalAddr() net.Addr                    { return s.local }
func (s *syntheticInviteSocket) ReadFrom([]byte) (int, net.Addr, error) { return 1, s.remote, nil }
func (s *syntheticInviteSocket) WriteTo(b []byte, _ net.Addr) (int, error) {
	s.writes++
	return len(b), nil
}
func (s *syntheticInviteSocket) Close() error { return nil }

func TestInviteUDPWatch(t *testing.T) {
	for _, addrs := range [][2]string{
		{"10.0.1.1:5010", "10.0.1.2:5011"},
		{"[fd10::1]:5010", "[fd10::2]:5011"},
	} {
		p, err := NewInviteUDP(addrs[0], addrs[1])
		if err != nil {
			t.Fatal(err)
		}
		w := &fakeInviteWatch{}
		const up = net.FlagUp | net.FlagRunning
		prefix := netip.PrefixFrom(p.local.Addr(), p.local.Addr().BitLen()-8)
		links := []inviteLink{{up, prefix, 1}}
		scans := 0
		p.links = func() ([]inviteLink, error) { scans++; return links, nil }
		s := &syntheticInviteSocket{local: net.UDPAddrFromAddrPort(p.local), remote: p.Peer()}
		d := &inviteDatagrams{PacketConn: s, pair: p, watch: w}
		buf := make([]byte, 1)
		for range 128 {
			if _, _, err := d.ReadFrom(buf); err != nil {
				t.Fatal(err)
			}
			if _, err := d.WriteTo(buf, p.Peer()); err != nil {
				t.Fatal(err)
			}
		}
		if scans != 1 || w.points != 256 || s.writes != 128 {
			t.Fatal("per-packet interface scan or missing point check")
		}
		t.Logf("%s synthetic: 256 datagrams, %d full snapshot, %d point checks", p.network, scans, w.points)
		reject := func() {
			t.Helper()
			if _, err := d.WriteTo(buf, p.Peer()); err != protocol.ErrUnreachable || s.writes != 128 {
				t.Fatal("stale packet permission")
			}
		}
		w.down = true
		reject()
		w.down, w.invalidate = false, true
		reject()
		links = append(links, inviteLink{up, netip.PrefixFrom(p.remote.Addr(), prefix.Bits()), 2})
		reject()
		links = links[:1]
		links[0].index = 3
		w.generation++
		reject()
		links[0].index = 1
		w.generation++
		if !d.active() || scans != 4 {
			t.Fatal("failed to refresh interface snapshot")
		}
		if d.Close() != nil || !w.closed {
			t.Fatal("watch leak")
		}
		reject()
		// Reject a failed initial snapshot before touching a real socket.
		links = nil
		failed := &fakeInviteWatch{}
		if c, err := p.Bind(t.Context(), failed); c != nil || err != protocol.ErrUnreachable || !failed.closed {
			t.Fatal("failed bind leaked watch")
		}
	}
}
