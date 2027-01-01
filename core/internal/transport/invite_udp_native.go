//go:build octact_native

package transport

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"

	"octact/core/internal/protocol"
	"octact/core/ports"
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
	pair       *InviteUDP
	watch      ports.InviteLinkWatch
	mu         sync.Mutex
	link       inviteLink
	generation uint64
	valid      bool
}

func (p *InviteUDP) Bind(ctx context.Context, monitor ports.InviteLinkMonitor) (net.PacketConn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d := &inviteDatagrams{pair: p}
	if monitor != nil && !p.local.Addr().IsLoopback() {
		watch, err := monitor.WatchInviteLink()
		if err != nil || watch == nil {
			return nil, protocol.ErrUnreachable
		}
		d.watch = watch
		defer func() {
			if d.PacketConn == nil {
				watch.Close()
			}
		}()
	}
	if !d.active() {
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
	d.PacketConn = c
	return d, nil
}

func (d *inviteDatagrams) Close() error {
	err := d.PacketConn.Close()
	if d.watch != nil {
		err = errors.Join(err, d.watch.Close())
	}
	return err
}

// Revalidate the complete address set on change. A notification during
// either lookup invalidates this packet. Keep the initial interface and
// prefix pinned even when the same IP reappears on a different link.
func (d *inviteDatagrams) active() bool {
	if d.watch == nil {
		return d.pair.Available()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	generation := d.watch.Generation()
	if !d.link.prefix.IsValid() || generation != d.generation {
		link, ok := d.pair.selectedLink()
		if !d.link.prefix.IsValid() && ok {
			d.link = link
		}
		d.valid = ok && link.index == d.link.index && link.prefix == d.link.prefix
		d.generation = generation
	}
	return d.valid && d.watch.Active(d.link.index, d.link.prefix) && d.watch.Generation() == generation
}

func (d *inviteDatagrams) matches(addr net.Addr) bool {
	return exactUDP(d.LocalAddr(), d.pair.local) && exactUDP(addr, d.pair.remote) && d.active()
}

func (d *inviteDatagrams) ReadFrom(buf []byte) (int, net.Addr, error) {
	for {
		n, addr, err := d.PacketConn.ReadFrom(buf)
		if err != nil {
			return 0, nil, err
		}
		if d.matches(addr) {
			return n, addr, nil
		}
	}
}

func (d *inviteDatagrams) WriteTo(buf []byte, addr net.Addr) (int, error) {
	if !d.matches(addr) {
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
