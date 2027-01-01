//go:build octact_native && octact_ice_lab

package transport

import (
	"net"
	"net/netip"
	"sync"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

// FieldBinding belongs to one socket, including the time spent waiting for
// identity, service observation and peer approval. Never replace its baseline.
type FieldBinding struct {
	bound   netip.AddrPort
	links   func() ([]inviteLink, error)
	mu      sync.Mutex
	initial inviteLink
	retired bool
}

func PinFieldBinding(bound netip.AddrPort, snapshot ports.FieldSnapshot) (*FieldBinding, error) {
	ip := bound.Addr()
	if bound.Port() == 0 || ip.Is4In6() || ip.Zone() != "" || !(ip.IsLoopback() || config.UsableIP(ip)) {
		return nil, protocol.ErrParams
	}
	b := &FieldBinding{bound: bound, links: inviteLinks}
	if snapshot != nil {
		b.links = fieldLinks(snapshot)
	}
	if !b.Available() {
		return nil, protocol.ErrUnreachable
	}
	return b, nil
}

func (b *FieldBinding) Available() bool { return b.check(nil) }

type fieldPermit struct {
	remote netip.Addr
	denied bool // protected by the binding mutex
}

func (b *FieldBinding) check(dest *fieldPermit) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.retired || dest != nil && dest.denied {
		return false
	}
	if b.bound.Addr().IsLoopback() {
		return true
	}
	links, err := b.links()
	// Select the source independently. A local alias or subnet edge at one
	// destination must not grant or change permission for the other.
	source := invitePair{local: b.bound, links: func() ([]inviteLink, error) { return links, err }}
	link, ok := source.selectedLink()
	if !ok || link.index <= 0 || b.initial.prefix.IsValid() && (b.initial.index != link.index || b.initial.prefix != link.prefix) {
		b.retired = true
		return false
	}
	b.initial = link
	if dest != nil {
		for _, l := range links {
			if l.prefix.Addr() == dest.remote || subnetEdge(l.prefix, dest.remote) {
				dest.denied = true
				return false
			}
		}
	}
	return true
}

// Permit rechecks the binding immediately, before the caller can wait for
// an offer. The service and peer have distinct immutable destinations.
func (b *FieldBinding) Permit(published, remote string) (*InviteUDP, error) {
	p, err := NewInviteUDP(published, remote)
	if err != nil {
		return nil, err
	}
	if _, _, ok := config.InvitePair(b.bound.String(), remote); !ok {
		return nil, protocol.ErrParams
	}
	dest := fieldPermit{remote: p.remote.Addr()}
	p.checkBinding = func() bool { return b.check(&dest) }
	if !p.Available() {
		return nil, protocol.ErrUnreachable
	}
	return p, nil
}

func fieldLinks(snapshot ports.FieldSnapshot) func() ([]inviteLink, error) {
	return func() ([]inviteLink, error) {
		all, err := snapshot()
		if err != nil {
			return nil, err
		}
		links := make([]inviteLink, 0, len(all))
		for _, entry := range all {
			if !entry.Prefix.IsValid() || entry.Prefix.Addr().Is4In6() {
				return nil, protocol.ErrUnreachable
			}
			var flags net.Flags
			if entry.Active {
				flags = net.FlagUp | net.FlagRunning
			}
			if entry.Loopback {
				flags |= net.FlagLoopback
			}
			links = append(links, inviteLink{flags, entry.Prefix, entry.Index})
		}
		return links, nil
	}
}

// WithFieldWindow shares the original source and destination checks with
// QUIC. A slow snapshot cannot authorize a connection after its cutoff.
func (p *InviteUDP) WithFieldWindow(open func() bool) *InviteUDP {
	guarded := *p
	guarded.checkBinding = func() bool { return open() && p.Available() && open() }
	return &guarded
}
