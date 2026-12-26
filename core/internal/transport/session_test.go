package transport

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
	p "octact/core/internal/protocol"
)

func logRequest(id string, ms int, stream string) p.Object {
	payload := p.Object{"path": "synthetic", "lines": 1}
	if stream != "" {
		payload["stream"] = stream
	}
	return p.Object{"jsonrpc": "2.0", "id": id, "method": "log.tail", "params": p.Object{"timeout_ms": ms, "payload": payload}}
}
func emptyLog() p.Object { return p.Object{"lines": []string{}, "truncated": false} }

func synthetic(t *testing.T, h handler) (*fixture, *Session, *Session) {
	t.Helper()
	f := setup(t)
	f.pair()
	f.a.methods = []string{"node.status", "log.tail"}
	f.b.methods = []string{"log.tail", "gui.capture"}
	f.b.handle = h
	a, b := f.connect()
	if !slices.Equal(a.Methods(), []string{"log.tail"}) || !slices.Equal(a.Methods(), b.Methods()) {
		t.Fatal("negotiation")
	}
	return f, a, b
}

func TestSyntheticParallel(t *testing.T) {
	_, a, _ := synthetic(t, func(_ context.Context, req p.Object, d *DataStream) (p.Object, error) {
		line, err := p.EncodeLogLine(req["id"].(string))
		if err != nil {
			return nil, err
		}
		return emptyLog(), d.Send(line)
	})
	var wg sync.WaitGroup
	for i := range 4 {
		id := string(rune('a' + i))
		wg.Go(func() {
			resp, err := a.Call(t.Context(), logRequest(id, 3000, randomID()), func(_ context.Context, d *DataStream) error {
				b, err := d.Receive()
				if err != nil {
					return err
				}
				line, err := p.DecodeLogLine(b)
				if err != nil || line != id {
					return p.ErrStream
				}
				if _, err = d.Receive(); err != io.EOF {
					return p.ErrStream
				}
				t.Logf("synthetic log | stream %d | accepted | data | EOF", d.st.StreamID())
				return nil
			})
			if err != nil || resp["result"] == nil {
				t.Errorf("parallel %v", err)
			}
		})
	}
	wg.Wait()
	if _, err := a.Call(t.Context(), logRequest("a", 3000, ""), nil); err != p.ErrRequest {
		t.Fatal("id reused")
	}
}

func TestPressureCancellation(t *testing.T) {
	blocked := make(chan struct{})
	stopped := make(chan struct{})
	_, a, b := synthetic(t, func(ctx context.Context, req p.Object, d *DataStream) (p.Object, error) {
		if req["id"] == "other" {
			return emptyLog(), nil
		}
		defer close(stopped)
		line, _ := p.EncodeLogLine(strings.Repeat("x", 8100))
		for i := range 1000 {
			if i == 34 {
				close(blocked)
			}
			if err := d.Send(line); err != nil {
				return nil, err
			}
		}
		return nil, p.ErrInternal
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := a.Call(ctx, logRequest("slow", 10000, randomID()), func(ctx context.Context, _ *DataStream) error { <-ctx.Done(); return ctx.Err() })
		done <- err
	}()
	select {
	case <-blocked:
	case <-time.After(3 * time.Second):
		t.Fatal("no pressure")
	}
	if resp, err := a.Call(t.Context(), logRequest("other", 2000, ""), nil); err != nil || resp["result"] == nil {
		t.Fatal("control blocked")
	}
	cancel()
	select {
	case err := <-done:
		if err != canceled {
			t.Fatal("cancel reason", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked call")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("worker leaked")
	}
	if !a.valid() || !b.valid() {
		t.Fatal("cancel destroyed session")
	}
	t.Log("window full | second control result | cancel | terminal | worker released")
}

// Model a parent whose deadline has passed before the timer goroutine
// publishes cancellation. WithDeadline inherits this earlier deadline.
type delayedDeadline struct {
	context.Context
	until time.Time
}

func (d delayedDeadline) Deadline() (time.Time, bool) { return d.until, true }

func TestControlDeadlineBeforeNotification(t *testing.T) {
	release := make(chan struct{})
	_, a, b := synthetic(t, func(ctx context.Context, req p.Object, _ *DataStream) (p.Object, error) {
		switch req["id"] {
		case "late-success":
			<-release
		case "late-timeout":
			<-ctx.Done()
			return nil, canceled
		case "early-timeout":
			return nil, timeout
		}
		return emptyLog(), nil
	})
	for _, id := range []string{"late-success", "late-timeout"} {
		ctx := delayedDeadline{t.Context(), time.Now().Add(60 * time.Millisecond)}
		if id == "late-success" {
			time.AfterFunc(time.Until(ctx.until), func() { close(release) })
		}
		response, err := a.Call(ctx, logRequest(id, 120, ""), nil)
		if err != timeout || response != nil || time.Now().Before(ctx.until) || ctx.Err() != nil {
			t.Errorf("%s: response=%v err=%v", id, response, err)
		}
	}
	// A peer may fail before our budget expires. Keep its validated envelope.
	response, err := a.Call(t.Context(), logRequest("early-timeout", 3000, ""), nil)
	failure, _ := response["error"].(p.Object)
	if code, ok := p.ErrorCode(failure); err != nil || !ok || code != timeout {
		t.Fatalf("early failure: response=%v err=%v", response, err)
	}
	if response, err := a.Call(t.Context(), logRequest("after", 3000, ""), nil); err != nil || response["result"] == nil || !b.valid() {
		t.Fatal("subsequent call", err)
	}
}

func TestControlLimitAndDisconnect(t *testing.T) {
	entered := make(chan struct{}, 16)
	var finished atomic.Int32
	_, a, b := synthetic(t, func(ctx context.Context, _ p.Object, _ *DataStream) (p.Object, error) {
		entered <- struct{}{}
		defer finished.Add(1)
		<-ctx.Done()
		return nil, canceled
	})
	if response, err := a.Call(t.Context(), logRequest("budget", 120, ""), nil); err != timeout || response != nil {
		t.Fatalf("deadline: response=%v err=%v", response, err)
	}
	receive(t, entered)
	// The server queues its reply before its deferred slot removal.
	waitFor(t, func() bool { return b.lookup("budget") == nil })
	var clients sync.WaitGroup
	for range 16 {
		clients.Go(func() {
			if response, err := a.Call(t.Context(), logRequest(randomID(), 8000, ""), nil); err != p.ErrStream || response != nil {
				t.Errorf("disconnect: response=%v err=%v", response, err)
			}
		})
	}
	for range 16 {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("missing worker")
		}
	}
	if _, err := a.Call(t.Context(), logRequest("busy", 2000, ""), nil); err != busy {
		t.Fatal("overload")
	}
	a.tcp.Close()
	clients.Wait()
	awaitDone(t, a, b)
	if finished.Load() != 17 {
		t.Fatal("worker leak")
	}
}

func sendAttach(t *testing.T, l *link, id, token, kind string) *yamux.Stream {
	t.Helper()
	st, err := l.mux.OpenStream()
	if err != nil {
		t.Fatal("stream")
	}
	st.SetDeadline(time.Now().Add(5 * time.Second))
	body, err := p.Encode(p.Attach, p.Object{"protocol_version": p.Version, "id": id, "kind": kind, "stream": token})
	if err != nil || p.WriteAttach(st, body) != nil {
		t.Fatal("attach")
	}
	return st
}

func TestOutOfOrderAndWrongSession(t *testing.T) {
	f, a, b := synthetic(t, func(_ context.Context, _ p.Object, _ *DataStream) (p.Object, error) { return emptyLog(), nil })
	other, second := f.connect()
	for _, mode := range []string{"early", "wrong-kind", "wrong-token", "early-data", "other-session"} {
		stream := randomID()
		side, target := a, b
		if mode == "other-session" {
			side, target = other, second
		}
		tok, k := stream, "log"
		if mode == "wrong-token" {
			tok = randomID()
		}
		if mode == "wrong-kind" {
			k = "capture"
		}
		st := sendAttach(t, side.link, mode, tok, k)
		if mode == "early-data" {
			if err := p.WriteChunk(st, p.Data, []byte("x")); err != nil {
				t.Fatal(err)
			}
			if _, err := side.mux.Ping(); err != nil {
				t.Fatal("data barrier")
			}
		}
		waitFor(t, func() bool { target.mu.Lock(); defer target.mu.Unlock(); return target.waiting[mode] != nil })
		raw, err := p.Encode(p.Request, logRequest(mode, 5000, stream))
		if err != nil {
			t.Fatal(err)
		}
		c := &invocation{response: make(chan []byte, 1)}
		a.mu.Lock()
		a.calls[mode] = c
		a.mu.Unlock()
		a.enqueue(write{raw: raw, ctx: a.ctx})
		yes, err := p.ReadAcceptance(st)
		if err != nil || yes != (mode == "early") {
			t.Fatalf("%s acceptance %v %v", mode, yes, err)
		}
		call, _ := p.Bind(raw)
		select {
		case result := <-c.response:
			resp, err := call.DecodeResponse(result)
			if err != nil || (resp["result"] != nil) != yes {
				t.Fatal(mode, "terminal")
			}
			if !yes && resp["error"].(p.Object)["data"].(p.Object)["error_code"] != "ERR_STREAM" {
				t.Fatal("wrong code")
			}
		case <-time.After(4 * time.Second):
			t.Fatal("no terminal")
		}
		a.remove(mode)
		st.Close()
		t.Logf("%s | attach before request | acceptance=%v | terminal validated", mode, yes)
	}
}

func TestBadFirstStreamAndPairIsolation(t *testing.T) {
	f := setup(t)
	f.pair()
	for _, mode := range []string{"first-three", "pair-business", "pair-hello", "pair-extra"} {
		proto := sessionALPN
		if mode != "first-three" {
			f.invite()
			proto = pairALPN
		}
		server := f.accept()
		tcp, err := net.Dial("tcp", f.ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		conn := tls.Client(tcp, f.a.config(proto, func(fp string) error {
			if fp != f.ga.pin {
				return auth
			}
			return nil
		}))
		if err = conn.HandshakeContext(t.Context()); err != nil {
			t.Fatal(err)
		}
		if mode == "first-three" {
			// Yamux WINDOW_UPDATE with SYN and stream id 3.
			if _, err := conn.Write([]byte{0, 1, 0, 1, 0, 0, 0, 3, 0, 0, 0, 0}); err != nil {
				t.Fatal(err)
			}
		} else {
			cfg := yamux.DefaultConfig()
			cfg.LogOutput = io.Discard
			mux, err := yamux.Client(conn, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer mux.Close()
			st, err := mux.OpenStream()
			if err != nil {
				t.Fatal(err)
			}
			raw, err := p.Encode(p.Request, logRequest("no", 3000, ""))
			if mode == "pair-hello" {
				raw, err = p.Encode(p.Hello, p.Object{"protocol_version": p.Version, "os": "windows", "arch": "amd64", "methods": []string{}, "node_id": f.a.store.Fingerprint()})
			}
			if mode == "pair-extra" {
				_, err = mux.OpenStream()
			} else if err == nil {
				err = p.WriteControl(st, raw)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		select {
		case r := <-server:
			if r.err == nil || r.s != nil {
				t.Fatal(mode)
			}
		case <-time.After(2 * time.Second):
			t.Fatal(mode, "not rejected")
		}
		tcp.Close()
	}
}
