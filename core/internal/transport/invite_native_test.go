//go:build octact_native

package transport

import (
	"net"
	"net/netip"
	"testing"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

type inviteSocket struct {
	net.Conn
	local, remote *net.TCPAddr
}

func (c inviteSocket) LocalAddr() net.Addr  { return c.local }
func (c inviteSocket) RemoteAddr() net.Addr { return c.remote }

func TestInviteTCPInterfaces(t *testing.T) {
	const up = net.FlagUp | net.FlagRunning
	for _, test := range []struct {
		name, prefix, peer, other string
		flags                     net.Flags
		want                      bool
	}{
		{"private", "10.0.4.7/23", "10.0.4.255", "", up, true},
		{"routed", "172.30.0.1/28", "10.7.6.2", "", up, true},
		{"down", "10.0.4.7/23", "10.0.4.1", "", net.FlagRunning, false},
		{"inactive", "10.0.4.7/23", "10.0.4.1", "", net.FlagUp, false},
		{"loop interface", "10.0.4.7/23", "10.0.4.1", "", up | net.FlagLoopback, false},
		{"broadcast", "10.0.4.7/23", "10.0.5.255", "", up, false},
		{"network", "10.0.4.7/23", "10.0.4.0", "", up, false},
		{"local network", "10.0.4.0/23", "10.0.4.7", "", up, false},
		{"other broadcast", "10.0.4.7/23", "10.8.4.31", "10.8.4.20/28", up, false},
		{"duplicate", "10.0.4.7/23", "10.0.4.1", "10.0.4.7/24", up, false},
		{"self alias", "10.0.4.7/23", "10.0.4.1", "10.0.4.1/23", up, false},
		{"point to point", "10.0.4.6/31", "10.0.4.7", "", up | net.FlagPointToPoint, true},
		{"static IPv4", "93.184.216.34/32", "93.184.216.35", "", up, true},
		{"ULA", "fd10::2/64", "fd10::1", "", up, true},
		{"global IPv6", "2600::2/64", "2601::1", "", up, true},
		{"self IPv6", "2600::2/64", "2601::1", "2601::1/64", up, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			local := netip.MustParsePrefix(test.prefix)
			a := netip.AddrPortFrom(local.Addr(), 7680)
			b := netip.AddrPortFrom(netip.MustParseAddr(test.peer), 8765)
			p, err := NewInviteTCP(a.String(), b.String())
			if err != nil {
				t.Fatal(err)
			}
			links := []inviteLink{{test.flags, local, 1}}
			if test.other != "" {
				links = append(links, inviteLink{up, netip.MustParsePrefix(test.other), 2})
			}
			p.links = func() ([]inviteLink, error) { return links, nil }
			if p.Available() != test.want {
				t.Fatal("interface decision")
			}
			// Never dial the synthetic endpoints. Only exercise rejection
			// before the network boundary after their interface disappears.
			links = nil
			if p.Available() {
				t.Fatal("address disappeared")
			}
			if _, err := p.Dialer().DialPath(t.Context(), LAN, config.Host{LANAddr: b.String()}); err != protocol.ErrUnreachable {
				t.Fatal("stale dial")
			}
			p.links = func() ([]inviteLink, error) { return nil, net.ErrClosed }
			if p.Available() {
				t.Fatal("failed snapshot")
			}
		})
	}
}

func TestInviteTCPSocketPair(t *testing.T) {
	for _, addrs := range [][3]string{
		{"10.1.2.3:7680", "10.1.2.4:7681", "10.1.2.5:7681"},
		{"[fd10::1]:7680", "[fd10::2]:7681", "[fd10::3]:7681"},
	} {
		p, err := NewInviteTCP(addrs[0], addrs[1])
		if err != nil {
			t.Fatal(err)
		}
		tcp := net.TCPAddrFromAddrPort
		a, b, other := tcp(p.local), tcp(p.remote), tcp(netip.MustParseAddrPort(addrs[2]))
		fromA := tcp(netip.AddrPortFrom(p.local.Addr(), 42100))
		fromB := tcp(netip.AddrPortFrom(p.remote.Addr(), 42101))
		if !p.matches(inviteSocket{nil, a, fromB}, true) || !p.matches(inviteSocket{nil, fromA, b}, false) {
			t.Fatal("exact pair rejected")
		}
		for _, invalid := range []inviteSocket{{nil, other, b}, {nil, a, other}, {nil, fromA, fromB}, {nil, b, a}} {
			if p.matches(invalid, true) || p.matches(invalid, false) {
				t.Fatal("incorrect socket allowed")
			}
		}
		p.links = func() ([]inviteLink, error) { t.Fatal("unexpected interface lookup"); return nil, nil }
		if _, err := p.Dialer().DialPath(t.Context(), LAN, config.Host{LANAddr: fromB.String()}); err != protocol.ErrUnreachable {
			t.Fatal("wrong port")
		}
	}
}
