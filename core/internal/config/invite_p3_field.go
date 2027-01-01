//go:build octact_native && octact_ice_lab

package config

import "maps"

// RetireFieldInvite checks and removes one epoch atomically after shutdown.
// Never mistake a newer or differently scoped invitation for the old one.
func (p *Pairings) RetireFieldInvite(peer, id string, addr InviteAddresses) (bool, error) {
	p.store.mu.Lock()
	defer p.store.mu.Unlock()
	if p.store.pairings.active != p || p.state.Schema != 3 || !validID(id) || !ValidFingerprint(peer) || !addr.valid(3) {
		return false, ErrInvite
	}
	v := p.current()
	entry, ok := v.Inbound[peer]
	if ok && (entry.ID != id || entry.InviteAddresses != addr) {
		return false, ErrInvite
	}
	if !ok {
		return false, nil
	}
	v.Inbound = maps.Clone(v.Inbound)
	delete(v.Inbound, peer)
	return true, p.commit(v)
}
