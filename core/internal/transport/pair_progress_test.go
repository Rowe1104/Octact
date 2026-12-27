package transport

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	p "octact/core/internal/protocol"
)

// The first connection reaches a real TLS client but its responses are lost.
// The normal second connection must still pass pinning and explicit approval.
func TestPairSilentHandshakeRecovery(t *testing.T) {
	f := setup(t)
	if err := f.b.InviteGuest(t.Context(), []string{f.ln.Addr().String()}); err != nil {
		t.Fatal(err)
	}
	ctx, tr := TrackPair(t.Context())
	lost := f.acceptSilent(false)
	done := make(chan error, 1)
	go func() { _, err := f.a.PairGuest(ctx, "bench", f.gb.uri, true); done <- err }()
	select {
	case <-lost:
	case <-time.After(7 * time.Second):
		t.Fatal("silent socket not closed")
	}
	server := f.accept()
	view := f.pending()
	if len(f.b.Peers(true)) != 0 {
		t.Fatal("trusted before approval")
	}
	if err := f.b.Decide(view, f.a.store.Fingerprint(), true); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if x := <-server; x.err != nil {
		t.Fatal(x.err)
	}
	if tr.dials != 2 || tr.handshakes != 2 || !tr.submitted {
		t.Fatal("recovery budget", tr.dials, tr.handshakes)
	}
	t.Log("first TLS got zero reply bytes; second attempt paired after explicit approval")
}

func (f *fixture) acceptSilent(partial bool) <-chan struct{} {
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		c, e := f.ln.AcceptTCP()
		if e != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(7 * time.Second))
		if partial {
			_, _ = c.Write([]byte{22})
		}
		_, _ = io.Copy(io.Discard, c)
	}()
	return ended
}

func TestPairNoRetryAfterTLSData(t *testing.T) {
	f := setup(t)
	ctx, tr := TrackPair(t.Context())
	done := f.acceptSilent(true)
	_, err := f.a.PairGuest(ctx, "bench", f.invite(), true)
	<-done
	if err != timeout || tr.dials != 1 || tr.phase != "tls" || tr.submitted || tr.silent || len(f.b.Peers(true)) != 0 {
		t.Fatal("unsafe retry or wrong outcome", err, tr.phase, tr.dials)
	}
	t.Log("partial TLS response timed out; no second dial")
}

func TestPairFailureBoundaries(t *testing.T) {
	t.Run("pin", func(t *testing.T) {
		f := setup(t)
		uri := f.invite()
		old := f.ga.pin
		f.ga.pin = randomID()
		server := f.accept()
		ctx, tr := TrackPair(t.Context())
		_, err := f.a.PairGuest(ctx, "bench", strings.Replace(uri, old, f.ga.pin, 1), true)
		if err != auth || (<-server).err == nil || tr.dials != 1 || tr.submitted || tr.Failure(err)["category"] != "denied" {
			t.Fatal("pin failure", err)
		}
	})
	for _, action := range []string{"reject", "cancel", "stop", "deadline"} {
		t.Run(action, func(t *testing.T) {
			f := setup(t)
			uri := f.invite()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if action == "deadline" {
				var end context.CancelFunc
				ctx, end = context.WithTimeout(ctx, 2*time.Second)
				defer end()
			}
			ctx, tr := TrackPair(ctx)
			server := f.accept()
			done := make(chan error, 1)
			go func() { _, e := f.a.PairGuest(ctx, "bench", uri, true); done <- e }()
			a := f.pending()
			switch action {
			case "reject":
				if f.b.Decide(a, "", false) != auth {
					t.Fatal("reject")
				}
			case "stop":
				f.b.Stop()
			case "cancel":
				cancel()
			}
			err := <-done
			if err == nil || tr.dials != 1 || tr.handshakes != 1 || !tr.submitted {
				t.Fatal("replayed or accepted", err)
			}
			if action == "reject" && err != auth {
				t.Fatal("refusal misclassified", err)
			}
			if action == "deadline" && err != timeout {
				t.Fatal("timeout misclassified", err, tr.phase)
			}
			if x := <-server; x.err == nil {
				t.Fatal("unexpected approval")
			}
			if f.b.Decide(a, a.FP, true) == nil || len(f.b.Peers(true))+len(f.a.Peers(false)) != 0 {
				t.Fatal("late grant")
			}
			t.Log(action, tr.phase, tr.Failure(err)["category"], "one dial; no late grant")
		})
	}
}

func TestPairReplyDeadlineAndExtraData(t *testing.T) {
	for _, payload := range []string{"", "body", "extra"} {
		t.Run("reply-"+payload, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := net.Pipe()
				defer a.Close()
				defer b.Close()
				end := time.Now().Add(time.Second)
				if err := a.SetReadDeadline(end); err != nil {
					t.Fatal(err)
				}
				ctx, tr := TrackPair(t.Context())
				tr.stage("reply")
				if payload != "" {
					go func() {
						_ = p.WriteControl(b, []byte("{}"))
						if payload == "extra" {
							_, _ = b.Write([]byte{1})
						}
					}()
				}
				_, err := readPairReply(a, end, nil, time.Now(), tr)
				if payload == "extra" {
					if err != auth {
						t.Fatal("extra accepted")
					}
					return
				}
				if !timedOut(err) || pairIO(ctx, err) != timeout || (payload == "" && tr.phase != "reply") || (payload != "" && tr.phase != "eof") {
					t.Fatal("deadline", tr.phase, err)
				}
			})
		})
	}
	ctx, tr := TrackPair(t.Context())
	tr.stage("write")
	if pairIO(ctx, io.ErrShortWrite) != auth || tr.Failure(auth)["category"] != "interrupted" {
		t.Fatal("short write")
	}
	if pairIO(ctx, errors.New("sensitive")) != auth {
		t.Fatal("unknown error")
	}
}

func TestBoundPairFailureBeforeEOF(t *testing.T) {
	id := randomID()
	req := p.Object{"jsonrpc": "2.0", "id": id, "method": "pair.complete", "params": p.Object{
		"request_id": uuid(time.Now()), "timeout_ms": 5000,
		"payload": p.Object{"tok": randomID(), "client_name": "controller", "client_os": "windows"}}}
	raw, e := p.Encode(p.Request, req)
	if e != nil {
		t.Fatal(e)
	}
	call, e := p.Bind(raw)
	if e != nil {
		t.Fatal(e)
	}
	ctx, tr := TrackPair(t.Context())
	tr.stage("eof")
	for _, code := range []p.Code{timeout, auth} {
		frame, e := call.EncodeResponse(failure(id, code))
		if e != nil {
			t.Fatal(e)
		}
		if got := replyFailure(ctx, call, frame, context.DeadlineExceeded); got != code {
			t.Fatal("wrong classification", got, code)
		}
	}
	if got := replyFailure(ctx, call, []byte("{}"), context.DeadlineExceeded); got != auth {
		t.Fatal("unbound response")
	}
	granted, e := call.EncodeResponse(success(id, p.Object{"node_id": randomID(), "scopes": []string{"readonly"}}))
	if e != nil {
		t.Fatal(e)
	}
	if got := replyFailure(ctx, call, granted, context.DeadlineExceeded); got != timeout {
		t.Fatal("success without EOF", got)
	}
}
