//go:build octact_native && octact_ice_lab

package transport

import (
	"net"
	"sync"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

// NewFieldUDP validates the physical and published tuples separately. The
// nominated socket exposes the latter. Never bind to a translated address.
func NewFieldUDP(bound, published, remote string, snapshot ports.FieldSnapshot) (*InviteUDP, error) {
	p, err := NewInviteUDP(published, remote)
	if err != nil {
		return nil, err
	}
	physical, err := NewInviteUDP(bound, remote)
	if err != nil {
		return nil, err
	}
	if physical.local.Addr().IsLoopback() {
		return p, nil
	}
	if snapshot != nil {
		physical.links = fieldLinks(snapshot)
	}
	// A changed adapter or prefix permanently retires this round, even
	// when an address later reappears. Serialize concurrent packet checks.
	var mu sync.Mutex
	var initial inviteLink
	var retired bool
	p.checkBinding = func() bool {
		mu.Lock()
		defer mu.Unlock()
		if retired {
			return false
		}
		link, ok := physical.selectedLink()
		if !ok || link.index <= 0 || initial.prefix.IsValid() && (initial.index != link.index || initial.prefix != link.prefix) {
			retired = true
			return false
		}
		initial = link
		return true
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
