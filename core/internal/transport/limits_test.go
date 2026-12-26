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
		a, err := f.b.reserve(t.Context(), ip)
		if err != nil {
			t.Fatal("unexpected rate limit")
		}
		if err := f.b.charge(t.Context(), a, "same"); (i >= 5) != (err == limited) {
			t.Fatal("fp rate")
		}
		if i%5 == 4 {
			if _, err := f.b.reserve(t.Context(), ip); err != limited {
				t.Fatal("ip rate")
			}
		}
	}
	if _, err := f.b.reserve(t.Context(), "new"); err != limited {
		t.Fatal("instance rate")
	}
	f.offset.Add(int64(time.Minute))
	if _, err := f.b.reserve(t.Context(), "new"); err != nil {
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
	if serverErr, clientErr := receive(t, server).err, receive(t, done); serverErr != nil || clientErr != storage {
		t.Fatal("commit failure", serverErr, clientErr)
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
	target, tok, err := parseInvite(f.invite())
	if err != nil {
		t.Fatal(err)
	}
	// Establish both authenticated channels before either sends a token.
	// Both requests now contend at consumption, regardless of scheduling.
	var links []*link
	var servers []<-chan accepted
	for range 2 {
		servers = append(servers, f.accept())
		l, err := f.a.dial(t.Context(), target, true)
		if err != nil {
			t.Fatal(err)
		}
		defer l.close()
		links = append(links, l)
	}
	// Both first streams must be acknowledged by the server, even on TLS
	// implementations where the client finishes before client verification.
	for _, l := range links {
		if _, err := l.mux.Ping(); err != nil {
			t.Fatal("pair barrier")
		}
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, l := range links {
		raw, err := p.Encode(p.Request, p.Object{"jsonrpc": "2.0", "id": randomID(), "method": "pair.complete", "params": p.Object{
			"request_id": uuid(f.now()), "timeout_ms": 5000,
			"payload": p.Object{"tok": tok, "client_name": "controller", "client_os": "windows"}}})
		if err != nil {
			t.Fatal(err)
		}
		call, err := p.Bind(raw)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			<-start
			if err := p.WriteControl(l.control, raw); err != nil {
				results <- err
				return
			}
			body, err := p.ReadControl(l.control)
			if err != nil {
				results <- err
				return
			}
			resp, err := call.DecodeResponse(body)
			if err == nil && resp["error"] != nil {
				err = p.Code(resp["error"].(p.Object)["data"].(p.Object)["error_code"].(string))
			}
			results <- err
		}()
	}
	close(start)
	a := f.pending()
	if err := receive(t, results); err != used {
		t.Fatal("second consumer", err)
	}
	if err := f.b.Decide(a, f.a.store.Fingerprint(), true); err != nil {
		t.Fatal(err)
	}
	if err := receive(t, results); err != nil {
		t.Fatal("winner", err)
	}
	commits := 0
	for _, server := range servers {
		switch err := receive(t, server).err; err {
		case nil:
			commits++
		case used:
		default:
			t.Fatal(err)
		}
	}
	if commits != 1 || f.b.in.Revision != 1 || len(f.b.in.Peers) != 1 {
		t.Fatal("multiple winners")
	}
}
