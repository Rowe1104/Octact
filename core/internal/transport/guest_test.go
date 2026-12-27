package transport

import (
	"context"
	"net"
	"slices"
	"testing"
	"time"

	"octact/core/internal/identity"
)

// Only this test gate maps the overlay API to a private loopback fixture.
func (g *local) DialOverlay(ctx context.Context, name, pin, ep string) (net.Conn, error) {
	if pin != g.pin {
		return nil, auth
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", ep)
}

func (f *fixture) guest(alias string) (identity.Peer, string) {
	t := f.t
	t.Helper()
	if e := f.b.InviteGuest(t.Context(), []string{f.ln.Addr().String()}); e != nil {
		t.Fatal(e)
	}
	ticket := f.gb.uri
	server := f.accept()
	var peer identity.Peer
	result := make(chan error, 1)
	go func() {
		var e error
		peer, e = f.a.PairGuest(t.Context(), alias, ticket, true)
		result <- e
	}()
	pending := f.pending()
	if e := f.b.Decide(pending, f.a.store.Fingerprint(), true); e != nil {
		t.Fatal(e)
	}
	if e := <-result; e != nil {
		t.Fatal(e)
	}
	if x := <-server; x.err != nil {
		t.Fatal(x.err)
	}
	f.a.Stop()
	if e := f.a.ActivateWithGuest(1, &peer); e != nil {
		t.Fatal(e)
	}
	return peer, ticket
}

func TestTwoGuestRoundsAndRevocation(t *testing.T) {
	f := setup(t)
	first, ticket := f.guest("bench")
	a, b := f.connect()
	if !f.b.GuestConnected(true) || !f.a.GuestConnected(false) {
		t.Fatal("missing guest leases")
	}
	fp := f.a.store.Fingerprint()
	grant := f.b.Peers(true)[fp]
	if !slices.Equal(grant.Scopes, []string{"readonly"}) {
		t.Fatal("unexpected scopes")
	}
	if _, e := f.b.Grant(fp, grant.Generation, []string{"readonly", "sync"}, false); e == nil {
		t.Fatal("expanded temporary permission")
	}
	if e := f.b.Revoke(fp); e != nil {
		t.Fatal(e)
	}
	waitFor(t, func() bool { return !b.Active() && !a.Active() })
	f.b.Stop()
	if e := f.b.Activate(1); e != nil {
		t.Fatal(e)
	}
	if e := f.b.InviteGuest(t.Context(), []string{f.ln.Addr().String()}); e != nil {
		t.Fatal(e)
	}
	reject := f.accept()
	if _, e := f.a.PairGuest(t.Context(), "bench", ticket, true); e == nil {
		t.Fatal("replayed invitation")
	}
	<-reject
	if _, ok := f.b.Pending(); ok {
		t.Fatal("stale approval")
	}
	if f.a.Peers(false)["bench"].Generation != first.Generation {
		t.Fatal("failed candidate replaced peer")
	}
	second, _ := f.guest("bench")
	if second.Generation == first.Generation || second.FP != first.FP {
		t.Fatal("incorrect rollover")
	}
	a, b = f.connect()
	start := time.Now()
	f.b.Stop()
	waitFor(t, func() bool { return !a.Active() && !b.Active() })
	t.Log("peer session observed closed after one-sided stop", time.Since(start))
	f.a.Stop()
	if f.a.GuestConnected(false) || f.b.GuestConnected(true) {
		t.Fatal("lease survived stop")
	}
	if len(f.a.Peers(false))+len(f.b.Peers(true)) != 0 {
		t.Fatal("expired peers still visible")
	}
	for _, n := range []*Node{f.a, f.b} {
		for _, in := range []bool{false, true} {
			book, e := n.store.Load(in)
			if e != nil || len(book.Peers) != 0 {
				t.Fatal("temporary grant persisted")
			}
		}
	}
}

func TestGuestCannotReplaceManualBindings(t *testing.T) {
	f := setup(t)
	f.pair()
	before := f.a.Peers(false)["bench"]
	inbound := f.b.Peers(true)[f.a.store.Fingerprint()]
	other := setup(t)
	if _, e := f.a.PairGuest(t.Context(), "bench", other.invite(), true); e == nil {
		t.Fatal("alias replaced")
	}
	if _, e := f.a.PairGuest(t.Context(), "bench", f.invite(), true); e == nil {
		t.Fatal("manual binding replaced")
	}
	f.guest("visit-test")
	f.b.Stop()
	f.a.Stop()
	got := f.a.Peers(false)["bench"]
	after := f.b.Peers(true)[inbound.FP]
	if got.FP != before.FP || got.Generation != before.Generation || !slices.Equal(got.Endpoints, before.Endpoints) || after.Generation != inbound.Generation || !slices.Equal(after.Scopes, inbound.Scopes) {
		t.Fatal("long-term trust changed")
	}
}

func TestGuestCancellationBeforeApproval(t *testing.T) {
	f := setup(t)
	if err := f.b.InviteGuest(t.Context(), []string{f.ln.Addr().String()}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := f.accept()
	done := make(chan error, 1)
	go func() { _, e := f.a.PairGuest(ctx, "bench", f.gb.uri, true); done <- e }()
	pending := f.pending()
	cancel()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("cancelled pair committed")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation stalled")
	}
	<-server
	if f.b.Decide(pending, pending.FP, true) == nil || f.b.Offering() || len(f.b.Peers(true)) > 0 {
		t.Fatal("late approval")
	}
}
