package transport

import (
	"context"
	"testing"
	"time"

	p "octact/core/internal/protocol"
)

func TestLimitsAndBackoff(t *testing.T) {
	f := setup(t)
	f.invite()
	for i := range 30 {
		ip := string(rune('a' + i/5))
		a, err := f.b.reserve(ip)
		if err != nil {
			t.Fatal("unexpected rate limit")
		}
		if err := f.b.charge(a, "same"); (i >= 5) != (err == limited) {
			t.Fatal("fp rate")
		}
		if i%5 == 4 {
			if _, err := f.b.reserve(ip); err != limited {
				t.Fatal("ip rate")
			}
		}
	}
	if _, err := f.b.reserve("new"); err != limited {
		t.Fatal("instance rate")
	}
	f.offset.Add(int64(time.Minute))
	if _, err := f.b.reserve("new"); err != nil {
		t.Fatal(err)
	}
	for i, v := range []time.Duration{1, 2, 4, 8, 16, 30, 30} {
		d := backoff(i)
		if d < v*time.Second || d > v*time.Second*6/5 {
			t.Fatal("retry interval")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.a.Reconnect(ctx, "bench"); err != context.Canceled {
		t.Fatal("reconnect ignored cancellation")
	}
}

func TestLostOutboundCommitDoesNotCreateTrust(t *testing.T) {
	f := setup(t)
	uri := f.invite()
	server := f.accept()
	done := make(chan error, 1)
	go func() { done <- f.a.Pair(t.Context(), "bench", uri) }()
	a := f.pending()
	if err := f.a.store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.b.Decide(a, f.a.store.Fingerprint(), true); err != nil {
		t.Fatal(err)
	}
	if (<-server).err != nil || <-done != storage {
		t.Fatal("commit failure")
	}
	f.ga.route.Store(true)
	if _, err := f.a.Connect(t.Context(), "bench"); err != denied {
		t.Fatal("unconfirmed outbound")
	}
	if !f.b.allowed("listen", f.b.in.Peers[a.FP]) || f.b.Revoke(a.FP) != nil {
		t.Fatal("local cleanup")
	}
}

func TestRevokePendingStream(t *testing.T) {
	f, a, b := synthetic(t, func(context.Context, p.Object, *DataStream) (p.Object, error) { return emptyLog(), nil })
	st := sendAttach(t, a.link, "parked", randomID(), "log")
	defer st.Close()
	waitFor(t, func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.waiting) == 1 })
	if err := f.b.Revoke(f.a.store.Fingerprint()); err != nil {
		t.Fatal(err)
	}
	awaitDone(t, a, b)
	if _, err := a.Call(t.Context(), logRequest("late", 2000, ""), nil); err != revoked {
		t.Fatal("stale dispatch")
	}
}

func TestConcurrentPair(t *testing.T) {
	f := setup(t)
	uri := f.invite()
	done := make(chan error, 2)
	servers := []<-chan accepted{f.accept(), f.accept()}
	for range 2 {
		go func() { done <- f.a.Pair(t.Context(), "bench", uri) }()
	}
	a := f.pending()
	// Both clients have reached TCP before the winner can persist its alias.
	waitFor(t, func() bool { f.b.mu.Lock(); defer f.b.mu.Unlock(); return len(f.b.attempts) == 2 })
	if err := f.b.Decide(a, f.a.store.Fingerprint(), true); err != nil {
		t.Fatal(err)
	}
	wins, commits := 0, 0
	for _, server := range servers {
		if (<-server).err == nil {
			commits++
		}
		if <-done == nil {
			wins++
		}
	}
	if wins != 1 || commits != 1 || f.a.out.Revision != 1 || f.b.in.Revision != 1 {
		t.Fatal("multiple winners")
	}
}
