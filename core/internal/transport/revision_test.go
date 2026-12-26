package transport

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"octact/core/internal/identity"
	p "octact/core/internal/protocol"
)

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(3 * time.Second):
		t.Fatal("blocked at synchronization barrier")
	}
	panic("unreachable")
}

func TestPairLimitIndependence(t *testing.T) {
	for _, scope := range []string{"source", "instance"} {
		t.Run(scope, func(t *testing.T) {
			f := setup(t)
			f.pair()
			f.offset.Add(int64(61 * time.Second))
			uri := f.invite()
			// A real ClientHello and a bad token charge each source attempt.
			// Seed only the global case with independent synthetic source labels.
			limit := 5
			if scope == "instance" {
				limit = 30
				for i := range limit {
					if a, err := f.b.reserve(t.Context(), string(rune('a'+i/5))); err != nil || a == nil {
						t.Fatal("reserve")
					}
				}
			} else {
				_, tok, err := parseInvite(uri)
				if err != nil {
					t.Fatal(err)
				}
				for range limit {
					server := f.accept()
					err = f.a.Pair(t.Context(), "another", strings.Replace(uri, tok, randomID(), 1))
					if serverErr := receive(t, server).err; err != auth || serverErr != auth {
						t.Fatal("unexpected pair result", err, serverErr)
					}
				}
			}
			a, b := f.connect()
			a.Close()
			b.Close()
			server := f.accept()
			a, err := f.a.Reconnect(t.Context(), "bench")
			if err != nil {
				t.Fatal("reconnect", err)
			}
			b = receive(t, server).s
			if b == nil {
				t.Fatal("server")
			}
			a.Close()
			b.Close()
			if len(f.b.attempts) != limit {
				t.Fatal("normal handshake charged")
			}
			server = f.accept()
			if err = f.a.Pair(t.Context(), "another", uri); err == nil || receive(t, server).err != limited {
				t.Fatal("pair budget bypass")
			}
			t.Log("pair budget full | ordinary connect and reconnect passed | pair rejected")
		})
	}
}

// A valid no-op cancel holds the sole writer before its frame. Deadlines
// below are tested while the barrier is still held, independently of RTT.
type writerBarrier struct {
	context.Context
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *writerBarrier) Err() error {
	b.once.Do(func() { close(b.entered); <-b.release })
	return b.Context.Err()
}

func holdWriter(t *testing.T, s *Session) func() {
	t.Helper()
	b := &writerBarrier{s.ctx, make(chan struct{}), make(chan struct{}), sync.Once{}}
	resume := sync.OnceFunc(func() { close(b.release) })
	t.Cleanup(resume)
	raw, err := p.Encode(p.Cancel, p.Object{"jsonrpc": "2.0", "method": "octact.cancel", "params": p.Object{"id": "unused"}})
	if err != nil || !s.enqueue(write{raw: raw, ctx: b}) {
		t.Fatal("barrier")
	}
	receive(t, b.entered)
	return resume
}

func TestQueuedCancellation(t *testing.T) {
	seen := make(chan string, 8)
	_, a, b := synthetic(t, func(_ context.Context, req p.Object, _ *DataStream) (p.Object, error) {
		seen <- req["id"].(string)
		return emptyLog(), nil
	})
	resume := holdWriter(t, a)
	run := func(ctx context.Context, id string, ms int) <-chan error {
		result := make(chan error, 1)
		go func() {
			resp, err := a.Call(ctx, logRequest(id, ms, ""), nil)
			if err == nil && resp["result"] == nil {
				err = p.ErrInternal
			}
			result <- err
		}()
		return result
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := run(ctx, "cancel", 6000)
	other := run(t.Context(), "other", 6000)
	waitFor(t, func() bool { return len(a.writes) == 2 })
	cancel()
	if err := receive(t, first); err != canceled || !a.valid() {
		t.Fatal("queued cancel", err)
	}
	slow := run(t.Context(), "deadline", 250)
	waitFor(t, func() bool { return len(a.writes) == 3 })
	if err := receive(t, slow); err != timeout || !a.valid() {
		t.Fatal("queued timeout", err)
	}
	resume()
	if err := receive(t, other); err != nil {
		t.Fatal("concurrent call", err)
	}
	if err := receive(t, run(t.Context(), "after", 3000)); err != nil {
		t.Fatal("subsequent call", err)
	}
	if receive(t, seen) != "other" || receive(t, seen) != "after" || len(seen) != 0 {
		t.Fatal("unsent request dispatched")
	}
	unblock := holdWriter(t, a)
	lost := run(t.Context(), "disconnect", 6000)
	waitFor(t, func() bool { return len(a.writes) == 1 })
	a.tcp.Close()
	if err := receive(t, lost); err != p.ErrStream {
		t.Fatal("lost transport cause", err)
	}
	unblock()
	awaitDone(t, a, b)
	t.Log("queued cancel and timeout skipped | concurrent and subsequent calls completed | disconnected cleanly")
}

type blockedConfirmation struct {
	*local
	entered chan context.Context
	release chan struct{}
}

func (g *blockedConfirmation) Confirm(ctx context.Context, _ string) (string, error) {
	g.entered <- ctx
	<-g.release // An old native prompt may return even after cancellation.
	return g.pin, nil
}

func TestStopDuringConfirmation(t *testing.T) {
	f := setup(t)
	g := &blockedConfirmation{f.ga, make(chan context.Context, 1), make(chan struct{})}
	release := sync.OnceFunc(func() { close(g.release) })
	defer release()
	f.a.gate = g
	uri := f.invite()
	result := make(chan error, 1)
	go func() { result <- f.a.Pair(t.Context(), "bench", uri) }()
	ctx := receive(t, g.entered)
	f.a.Stop()
	if err := f.a.Activate(1); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() == nil {
		t.Fatal("old confirmation still live")
	}
	release()
	if receive(t, result) == nil || len(f.a.out.Peers) != 0 {
		t.Fatal("stale confirmation")
	}
	f.a.gate = f.ga
	f.pair()
}

func TestStopDuringHandshake(t *testing.T) {
	f := setup(t)
	f.pair()
	f.ga.route.Store(true)
	result := make(chan error, 1)
	go func() { _, err := f.a.Connect(t.Context(), "bench"); result <- err }()
	conn, err := f.ln.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if conn.SetReadDeadline(time.Now().Add(2*time.Second)) != nil {
		t.Fatal("deadline")
	}
	var first [1]byte
	if _, err := conn.Read(first[:]); err != nil || first[0] != 22 {
		t.Fatal("missing ClientHello")
	}
	f.a.Stop()
	if err := f.a.Activate(1); err != nil {
		t.Fatal(err)
	}
	if receive(t, result) == nil {
		t.Fatal("stale handshake")
	}
	f.connect()
}

func blockSave(t *testing.T, n *Node, fail bool) (<-chan struct{}, func()) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	t.Cleanup(resume)
	var once sync.Once
	n.save = func(in bool, b identity.Book) error {
		once.Do(func() { close(entered); <-release })
		if fail {
			return identity.ErrLocked
		}
		return n.store.Save(in, b)
	}
	return entered, resume
}

func stopBlocked(t *testing.T, n *Node) {
	t.Helper()
	done := make(chan struct{})
	go func() { n.Stop(); close(done) }()
	receive(t, done)
	if n.Activate(1) == nil {
		t.Fatal("reactivated during write")
	}
}

func TestStopDuringRevoke(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "commit", true: "failure"}[fail], func(t *testing.T) {
			f, a, b := synthetic(t, func(context.Context, p.Object, *DataStream) (p.Object, error) { return emptyLog(), nil })
			entered, resume := blockSave(t, f.b, fail)
			result := make(chan error, 1)
			go func() { result <- f.b.Revoke(f.a.store.Fingerprint()) }()
			receive(t, entered)
			defer resume()
			stopBlocked(t, f.b)
			if b.ctx.Err() == nil || b.valid() {
				t.Fatal("lease remained active")
			}
			if _, err := f.b.Connect(t.Context(), "bench"); err != denied {
				t.Fatal("dispatch while stopped")
			}
			awaitDone(t, a, b)
			resume()
			if err := receive(t, result); (fail && err != storage) || (!fail && err != nil) {
				t.Fatal("revoke", err)
			}
			if fail && f.b.Activate(1) == nil {
				t.Fatal("storage fault ignored")
			}
			f.a.Stop()
			f.b.Stop()
			f.a.store.Close()
			f.b.store.Close()
			f.start(false)
			if len(f.b.in.Peers) != 0 {
				t.Fatal("revocation lost on reopen")
			}
			t.Log("stop and teardown before disk release | reopen denied old grant")
		})
	}
}

func TestStopDuringApproval(t *testing.T) {
	f := setup(t)
	entered, resume := blockSave(t, f.b, false)
	defer resume()
	uri := f.invite()
	server := f.accept()
	client := make(chan error, 1)
	go func() { client <- f.a.Pair(t.Context(), "bench", uri) }()
	a := f.pending()
	done := make(chan error, 1)
	go func() { done <- f.b.Decide(a, f.a.store.Fingerprint(), true) }()
	receive(t, entered)
	stopBlocked(t, f.b)
	resume()
	if receive(t, done) == nil || receive(t, server).err == nil || receive(t, client) == nil {
		t.Fatal("stopped approval succeeded")
	}
	b, err := f.b.store.Load(true)
	if err != nil || len(b.Peers) != 0 {
		t.Fatal("stale grant persisted")
	}
	if err = f.b.Activate(1); err != nil {
		t.Fatal(err)
	}
	f.pair()
}

func TestStopInboundTLS(t *testing.T) {
	f := setup(t)
	gate := &listenSignal{f.gb, make(chan struct{}, 1)}
	f.b.gate = gate
	server := f.accept()
	conn, err := net.Dial("tcp", f.ln.Addr().String())
	if err != nil {
		t.Fatal("loopback")
	}
	defer conn.Close()
	receive(t, gate.entered)
	f.b.Stop()
	if err = f.b.Activate(1); err != nil {
		t.Fatal(err)
	}
	if receive(t, server).err == nil {
		t.Fatal("prior inbound survived")
	}
	f.b.gate = f.gb
	f.pair()
}

type listenSignal struct {
	*local
	entered chan struct{}
}

func (g *listenSignal) Allow(op, name, fp string, scopes []string, epoch, generation uint64) bool {
	if op == "listen" {
		g.entered <- struct{}{}
	}
	return g.local.Allow(op, name, fp, scopes, epoch, generation)
}
