//go:build octact_native

package transport

import (
	"context"
	"net"
	"net/netip"

	"octact/core/internal/protocol"
)

// InviteUDP permits exactly one pair, including both source ports.
type InviteUDP struct{ invitePair }

func NewInviteUDP(local, remote string) (*InviteUDP, error) {
	p, err := newInvitePair(local, remote, "udp")
	if err != nil {
		return nil, err
	}
	return &InviteUDP{p}, nil
}

func (p *InviteUDP) Peer() *net.UDPAddr { return net.UDPAddrFromAddrPort(p.remote) }

func exactUDP(addr net.Addr, want netip.AddrPort) bool {
	a, ok := addr.(*net.UDPAddr)
	return ok && a != nil && a.Zone == "" && a.Port == int(want.Port()) && a.AddrPort().Addr().Unmap() == want.Addr()
}

func (p *InviteUDP) Matches(local, remote net.Addr) bool {
	return exactUDP(local, p.local) && exactUDP(remote, p.remote) && p.Available()
}

// Expose only PacketConn and buffer sizing. Promoting UDPConn's batch or
// OOB methods would let quic-go bypass the per-datagram address checks.
type inviteDatagrams struct {
	net.PacketConn
	pair *InviteUDP
}

func (p *InviteUDP) Bind(ctx context.Context) (net.PacketConn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !p.Available() {
		return nil, protocol.ErrUnreachable
	}
	c, err := (&net.ListenConfig{}).ListenPacket(ctx, p.network, p.Local())
	if err != nil {
		return nil, protocol.ErrUnreachable
	}
	if !exactUDP(c.LocalAddr(), p.local) {
		c.Close()
		return nil, protocol.ErrUnreachable
	}
	return &inviteDatagrams{c, p}, nil
}

func (d *inviteDatagrams) ReadFrom(buf []byte) (int, net.Addr, error) {
	for {
		n, addr, err := d.PacketConn.ReadFrom(buf)
		if err != nil {
			return 0, nil, err
		}
		if d.pair.Matches(d.LocalAddr(), addr) {
			return n, addr, nil
		}
	}
}

func (d *inviteDatagrams) WriteTo(buf []byte, addr net.Addr) (int, error) {
	if !d.pair.Matches(d.LocalAddr(), addr) {
		return 0, protocol.ErrUnreachable
	}
	return d.PacketConn.WriteTo(buf, d.pair.Peer())
}

func (d *inviteDatagrams) SetReadBuffer(n int) error {
	return d.PacketConn.(*net.UDPConn).SetReadBuffer(min(n, 256<<10))
}

func (d *inviteDatagrams) SetWriteBuffer(n int) error {
	return d.PacketConn.(*net.UDPConn).SetWriteBuffer(min(n, 256<<10))
}
