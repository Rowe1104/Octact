//go:build octact_native && octact_ice_lab

package config

import "testing"

func TestFieldRetirementScope(t *testing.T) {
	store, legacy, _ := pairFixture(t)
	legacy.Close()
	pairs, err := store.OpenQUICPairings()
	if err != nil {
		t.Fatal(err)
	}
	defer pairs.Close()
	peer := NodeID([]byte("synthetic"))
	addr := InviteAddresses{UDP: "[::1]:3100", PeerUDP: "[::1]:3101"}
	first, err := pairs.IssueAt(peer, addr)
	if err != nil {
		t.Fatal(err)
	}
	next, err := pairs.IssueAt(peer, addr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = legacy.RetireFieldInvite(peer, next.ID, addr); err != ErrInvite {
		t.Fatal("wrong schema")
	}
	if _, err = pairs.RetireFieldInvite(peer, first.ID, addr); err != ErrInvite {
		t.Fatal("stale epoch")
	}
	wrong := addr
	wrong.PeerUDP = "[::1]:3102"
	if _, err = pairs.RetireFieldInvite(peer, next.ID, wrong); err != ErrInvite {
		t.Fatal("wrong tuple")
	}
	if _, err = pairs.Exchange(next, false); err != nil {
		t.Fatal("new grant affected")
	}
	if ok, err := pairs.RetireFieldInvite(peer, next.ID, addr); err != nil || !ok {
		t.Fatal("grant not retired")
	}

	if ok, err := pairs.RetireFieldInvite(peer, next.ID, addr); err != nil || ok {
		t.Fatal("revoke not visible")
	}
	if _, err = pairs.Exchange(next, true); err != ErrInvite {
		t.Fatal("retired receipt returned")
	}
}
