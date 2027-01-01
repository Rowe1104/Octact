//go:build octact_native && octact_ice_lab

package config

import (
	"context"
	"testing"
	"time"
)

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

func TestFieldExchangeCutoff(t *testing.T) {
	store, legacy, _ := pairFixture(t)
	legacy.Close()
	p, err := store.OpenQUICPairings()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	i, err := p.IssueAt(NodeID([]byte("synthetic")), InviteAddresses{UDP: "[::1]:3100", PeerUDP: "[::1]:3101"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, lookup := range []bool{false, true} {
		if _, err := p.ExchangeBefore(ctx, time.Now().Add(time.Minute), i, lookup); err != ErrInvite {
			t.Fatal("accepted canceled request")
		}
		if _, err := p.ExchangeBefore(t.Context(), time.Now().Add(-time.Second), i, lookup); err != ErrInvite {
			t.Fatal("accepted expired request")
		}
		if _, err := p.ExchangeBefore(t.Context(), time.Now().Add(time.Minute), i, lookup); err != nil {
			t.Fatal("rejected requests changed the original grant")
		}
	}
}
