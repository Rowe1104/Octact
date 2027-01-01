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
			if _, err := p.Bind(t.Context()); err != protocol.ErrUnreachable {
				t.Fatal("port substitution")
			}
			local.Close()
			s, err := p.Bind(t.Context())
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
		return []inviteLink{{net.FlagUp | net.FlagRunning, netip.MustParsePrefix("10.0.1.1/24")}}, nil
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
