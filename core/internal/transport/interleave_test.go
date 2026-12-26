package transport

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	p "octact/core/internal/protocol"
)

func TestStopDuringOutboundSave(t *testing.T) {
	f, a, b := synthetic(t, func(context.Context, p.Object, *DataStream) (p.Object, error) { return emptyLog(), nil })
	third := setup(t)
	f.gb.pin = third.b.store.Fingerprint()
	entered, resume := blockSave(t, f.b, false)
	defer resume()
	done := make(chan error, 1)
	uri := third.invite()
	server := third.accept()
	go func() { done <- f.b.Pair(t.Context(), "third", uri) }()
	view := third.pending()
	if err := third.b.Decide(view, f.b.store.Fingerprint(), true); err != nil {
		t.Fatal(err)
	}
	receive(t, entered)
	if receive(t, server).err != nil {
		t.Fatal("target approval")
	}
	// A healthy unrelated inbound lease still works during the outbound write.
	if resp, err := a.Call(t.Context(), logRequest("during", 2000, ""), nil); err != nil || resp["result"] == nil {
		t.Fatal("disk blocked dispatch", err)
	}
	stopBlocked(t, f.b)
	if b.ctx.Err() == nil || b.valid() {
		t.Fatal("stop did not cancel lease")
	}
	awaitDone(t, a, b)
	if _, err := a.Call(t.Context(), logRequest("after", 2000, ""), nil); err != revoked {
		t.Fatal("post-stop dispatch")
	}
	resume()
	if receive(t, done) == nil {
		t.Fatal("stale outbound grant")
	}
	book, err := f.b.store.Load(false)
	if err != nil || len(book.Peers) > 0 {
		t.Fatal("stale alias on disk")
	}
	if third.b.Revoke(f.b.store.Fingerprint()) != nil {
		t.Fatal("residual cleanup")
	}
}

func TestSerializedRemovals(t *testing.T) {
	f := setup(t)
	f.pair()
	second := setup(t)
	f.ga.pin = second.b.store.Fingerprint()
	uri := second.invite()
	server := second.accept()
	result := make(chan error, 2)
	go func() { result <- f.a.Pair(t.Context(), "second", uri) }()
	view := second.pending()
	if second.b.Decide(view, f.a.store.Fingerprint(), true) != nil || receive(t, server).err != nil || receive(t, result) != nil {
		t.Fatal("second pairing")
	}
	entered, resume := blockSave(t, f.a, false)
	defer resume()
	go func() { result <- f.a.Forget("bench") }()
	receive(t, entered)
	started := make(chan struct{})
	go func() { close(started); result <- f.a.Forget("second") }()
	receive(t, started)
	resume()
	for range 2 {
		if err := receive(t, result); err != nil {
			t.Fatal(err)
		}
	}
	book, err := f.a.store.Load(false)
	if err != nil || book.Revision != 4 || len(book.Peers) != 0 || len(f.a.out.Peers) != 0 {
		t.Fatal("lost concurrent update")
	}
}

func TestStreamErrorWins(t *testing.T) {
	_, a, b := synthetic(t, func(ctx context.Context, req p.Object, _ *DataStream) (p.Object, error) {
		if req["id"] == "after" {
			return emptyLog(), nil
		}
		<-ctx.Done()
		return nil, canceled
	})
	_, err := a.Call(t.Context(), logRequest("stream", 3000, randomID()), func(context.Context, *DataStream) error { return p.Code("ERR_HASH_MISMATCH") })
	if err != p.Code("ERR_HASH_MISMATCH") {
		t.Fatal("lost validation error", err)
	}
	if resp, err := a.Call(t.Context(), logRequest("after", 3000, ""), nil); err != nil || resp["result"] == nil || !b.valid() {
		t.Fatal("unrelated request", err)
	}
}

// Fail after the length header. Do not write any test bytes to the live link.
type shortBody struct{ calls int }

func (w *shortBody) Write(b []byte) (int, error) {
	w.calls++
	if w.calls == 1 {
		return len(b), nil
	}
	return 1, io.ErrShortWrite
}

func TestPartialControlWrite(t *testing.T) {
	_, a, b := synthetic(t, nil)
	s := &Session{link: a.link, writes: make(chan write, 1)}
	dst := new(shortBody)
	var wg sync.WaitGroup
	wg.Go(func() { s.writer(dst) })
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	err := s.sendRequest(ctx, []byte("partial"))
	wg.Wait()
	if err != p.ErrStream || dst.calls != 2 {
		t.Fatal("partial write retried or misclassified", err)
	}
	awaitDone(t, a, b)
}

func TestAdmissionSlots(t *testing.T) {
	var budget slots
	releases := []func(){}
	for i := range 4 {
		release, err := budget.take([]string{"a", "b"}[i%2], 4, 2)
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	if _, err := budget.take("c", 4, 2); err != limited {
		t.Fatal("instance cap")
	}
	releases[0]()
	if _, err := budget.take("b", 4, 2); err != limited {
		t.Fatal("source cap")
	}
	for _, release := range releases[1:] {
		release()
	}
	if budget.total != 0 || len(budget.byIP) != 0 {
		t.Fatal("slot leak")
	}
}
