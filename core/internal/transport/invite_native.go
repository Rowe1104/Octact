//go:build octact_native

package transport

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

// InviteTCP is an immutable pair of explicitly selected TCP listeners. Dial
// binds the local IP, not the listening port. Routing stays with the OS.
type InviteTCP struct{ invitePair }

type invitePair struct {
	local, remote netip.AddrPort
	network       string
	links         func() ([]inviteLink, error)
	checkBinding  func() bool // pre-bound ICE path only
}

func NewInviteTCP(local, remote string) (*InviteTCP, error) {
	p, err := newInvitePair(local, remote, "tcp")
	if err != nil {
		return nil, err
	}
	return &InviteTCP{p}, nil
}

func newInvitePair(local, remote, network string) (invitePair, error) {
	a, b, ok := config.InvitePair(local, remote)
	if !ok {
		return invitePair{}, protocol.ErrParams
	}
	if a.Addr().Is6() {
		network += "6"
	} else {
		network += "4"
	}
	return invitePair{local: a, remote: b, network: network, links: inviteLinks}, nil
}

func (p *invitePair) Local() string  { return p.local.String() }
func (p *invitePair) Remote() string { return p.remote.String() }

type inviteLink struct {
	flags  net.Flags
	prefix netip.Prefix
	index  int
}

func inviteLinks() ([]inviteLink, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var links []inviteLink
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			return nil, err
		}
		for _, addr := range addrs {
			prefix, err := netip.ParsePrefix(addr.String())
			if err != nil {
				return nil, err
			}
			links = append(links, inviteLink{iface.Flags, prefix, iface.Index})
		}
	}
	return links, nil
}

// A directed broadcast is meaningful only relative to a known prefix.
// /31 point-to-point and /32 host routes have no broadcast address.
func subnetEdge(prefix netip.Prefix, ip netip.Addr) bool {
	if !ip.Is4() || !prefix.Contains(ip) || prefix.Bits() > 30 {
		return false
	}
	b := ip.As4()
	mask := ^uint32(0) >> prefix.Bits()
	host := binary.BigEndian.Uint32(b[:]) & mask
	return host == 0 || host == mask
}

// Re-evaluate the local address before binding, issuing, accepting and
// dialing. Never discover a substitute or claim the peer is reachable.
func (p *invitePair) Available() bool {
	if p.checkBinding != nil {
		return p.checkBinding()
	}
	if p.local.Addr().IsLoopback() {
		// The exact loopback bind is checked by the kernel. In particular
		// a loopback fixture has no need to inspect the machine's LAN.
		return true
	}
	_, ok := p.selectedLink()
	return ok
}

func (p *invitePair) selectedLink() (inviteLink, bool) {
	local, remote := p.local.Addr(), p.remote.Addr()
	var selected inviteLink
	links, err := p.links()
	if err != nil {
		return inviteLink{}, false
	}
	found := false
	for _, link := range links {
		prefix := link.prefix
		if prefix.Addr() == remote || subnetEdge(prefix, remote) {
			return inviteLink{}, false
		}
		if prefix.Addr() == local {
			const up = net.FlagUp | net.FlagRunning
			if found || link.flags&up != up || link.flags&net.FlagLoopback != 0 ||
				prefix.Bits() <= 0 || subnetEdge(prefix, local) {
				return inviteLink{}, false
			}
			selected, found = link, true
		}
	}
	return selected, found
}

// Use the kernel socket addresses, never HTTP forwarding headers. In one
// direction the source port is ephemeral, the destination port is exact.
func (p *InviteTCP) matches(c net.Conn, inbound bool) bool {
	a, okA := c.LocalAddr().(*net.TCPAddr)
	b, okB := c.RemoteAddr().(*net.TCPAddr)
	if !okA || !okB {
		return false
	}
	from, to := a.AddrPort(), b.AddrPort()
	source, target := p.local, p.remote
	if inbound {
		from, to = to, from
		source, target = target, source
	}
	return from.Port() != 0 && from.Addr().Unmap() == source.Addr() &&
		to.Addr().Unmap() == target.Addr() && to.Port() == target.Port()
}

type inviteListener struct {
	net.Listener
	pair *InviteTCP
}

func (p *InviteTCP) Listen(ctx context.Context) (net.Listener, error) {
	if !p.Available() {
		return nil, protocol.ErrUnreachable
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, p.network, p.Local())
	if err != nil {
		return nil, protocol.ErrUnreachable
	}
	if ln.Addr().String() != p.Local() {
		ln.Close()
		return nil, protocol.ErrUnreachable
	}
	return &inviteListener{ln, p}, nil
}

func (l *inviteListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if l.pair.matches(c, true) && l.pair.Available() {
			return c, nil
		}
		c.Close()
	}
}

func (p *InviteTCP) Dialer() *PeerDialer {
	return &PeerDialer{nativeOnly: true, LANDial: func(ctx context.Context, addr string) (net.Conn, error) {
		if addr != p.Remote() || !p.Available() {
			return nil, protocol.ErrUnreachable
		}
		source := netip.AddrPortFrom(p.local.Addr(), 0)
		d := net.Dialer{LocalAddr: net.TCPAddrFromAddrPort(source)}
		c, err := d.DialContext(ctx, p.network, p.Remote())
		if err != nil {
			return nil, err
		}
		if !p.matches(c, false) || !p.Available() {
			c.Close()
			return nil, protocol.ErrUnreachable
		}
		return c, nil
	}}
}
