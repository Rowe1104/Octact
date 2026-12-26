package ipc

import (
	"bytes"
	"context"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/ports"
)

func invite(t *testing.T, display func(context.Context, []byte) error) (*Channel, *Channel) {
	a, b := configs("admin")
	a.Invitations = &Invitations{}
	b.Invitations = &Invitations{}
	a.Display = display
	x, y := pair(t, a, b)
	caller, err := x.Call(Object{"op": "admin", "verb": "invite", "args": Object{}, "request_id": reqID})
	check(t, err)
	issuer, err := y.Accept(t.Context())
	check(t, err)
	return caller, issuer
}
func TestPrivateReveal(t *testing.T) {
	var borrowed []byte
	const fake = "octact://pair?v=1"
	x, y := invite(t, func(_ context.Context, b []byte) error {
		borrowed = b
		if string(b) != fake {
			return ErrAuth
		}
		return nil
	})
	terminal := Object{"jsonrpc": "2.0", "id": reqID, "result": Object{"scopes": []string{"readonly"}, "expires_at": "2030-01-01T00:00:00.000Z"}}
	if y.Send(terminal) == nil {
		t.Fatal("terminal before shown")
	}
	secret := []byte(fake)
	check(t, y.Reveal(t.Context(), secret))
	if len(borrowed) != len(fake) || !bytes.Equal(secret, make([]byte, len(fake))) || !bytes.Equal(borrowed, secret) {
		t.Fatal("retained secret")
	}
	if y.Send(Object{"jsonrpc": "2.0", "id": reqID, "result": Object{"expires_at": fake, "scopes": []string{"readonly"}}}) == nil {
		t.Fatal("leak")
	}
	check(t, y.Send(terminal))
	e, err := x.Receive(t.Context())
	check(t, err)
	if !e.Terminal {
		t.Fatal("ordinary reveal event")
	}
	if _, err := x.m.Call(x.Request); err == nil {
		t.Fatal("duplicate")
	}
	if y.m.cfg.Invitations.claim(reqID, func() {}) {
		t.Fatal("reused across connections")
	}
}
func TestInviteInvalidation(t *testing.T) {
	for _, reason := range []string{"timeout", "disconnect", "duplicate"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				showing := make(chan struct{})
				x, y := invite(t, func(ctx context.Context, b []byte) error { close(showing); <-ctx.Done(); return ctx.Err() })
				secret := []byte("octact://pair?v=1")
				done := make(chan error, 1)
				start := time.Now()
				go func() { done <- y.Reveal(t.Context(), secret) }()
				<-showing
				switch reason {
				case "disconnect":
					x.m.Close()
				case "duplicate":
					if y.m.cfg.Invitations.claim(reqID, func() {}) {
						t.Fatal("duplicate pending")
					}
				}
				if err := <-done; err == nil {
					t.Fatal("activated")
				}
				if reason == "timeout" && time.Since(start) != 5*time.Second {
					t.Fatal(time.Since(start))
				}
				<-y.m.Done()
				<-x.m.Done()
				if y.reveal.secret != nil || !bytes.Equal(secret, make([]byte, len(secret))) {
					t.Fatal("not wiped")
				}
			})
		})
	}
}

type verified struct{}

func (verified) VerifyIndicatorPeer(p ports.PeerIdentity, c ports.IndicatorCreds) error {
	if p.PID != 11 || c.ExpectedBinary != "fixture" {
		return ErrAuth
	}
	return nil
}
func registration(t *testing.T, count *atomic.Int32) Registration {
	nonce, err := GenerateNonce()
	check(t, err)
	return Registration{
		Credentials: ports.IndicatorCreds{Instance: testID, SessionID: 7, Generation: 7, PID: 11, ExpectedBinary: "fixture", LaunchNonce: nonce},
		Verifier:    verified{}, SessionDone: t.Context().Done(), Probe: func(context.Context) error { return nil }, Emergency: func() { count.Add(1) },
	}
}
func indicator(t *testing.T, r Registration) (*Gate, *Channel) {
	g, err := NewGate(r)
	check(t, err)
	a, b := configs("api")
	a.Role = RoleDesktop
	b.Peer = a.Role
	a.PrivateNonce = r.Credentials.LaunchNonce
	b.Indicator = g
	client, _ := pair(t, a, b)
	watch, err := client.Call(Object{"op": "watch", "id": "test"})
	check(t, err)
	event, err := watch.Receive(t.Context())
	check(t, err)
	if event.Message["state"] != "idle" || g.Allowed() {
		t.Fatal("initially open")
	}
	return g, watch
}
func TestVisibleRequiredEachTime(t *testing.T) {
	var count atomic.Int32
	r := registration(t, &count)
	g, watch := indicator(t, r)
	for i := range 2 {
		done := make(chan error, 1)
		go func() { done <- g.Enter(t.Context(), "peer_1", "node.status") }()
		e, err := watch.Receive(t.Context())
		check(t, err)
		if g.Allowed() || number(e.Message, "generation") != 8+uint64(i) {
			t.Fatal("early grant")
		}
		if watch.Send(Object{"op": "visible", "generation": 7}) == nil {
			t.Fatal("stale visible")
		}
		check(t, watch.Send(Object{"op": "visible", "generation": e.Message["generation"]}))
		check(t, <-done)
		if !g.Allowed() {
			t.Fatal("closed")
		}
		check(t, g.Idle())
		_, err = watch.Receive(t.Context())
		check(t, err)
	}
	watch.m.Close()
	select {
	case <-g.stopped:
	case <-time.After(time.Second):
		t.Fatal("missed disconnect")
	}
	if g.Allowed() || g.Enter(t.Context(), "peer_1", "") == nil {
		t.Fatal("automatic resume")
	}
}
func TestIndicatorLossAfterVisibleFencesControlledInterval(t *testing.T) {
	var count atomic.Int32
	r := registration(t, &count)
	lost := make(chan struct{})
	r.SessionDone = lost
	g, watch := indicator(t, r)
	done := make(chan error, 1)
	go func() { done <- g.Enter(t.Context(), "peer-1", "node.status") }()
	ev, e := watch.Receive(t.Context())
	check(t, e)
	check(t, watch.Send(Object{"op": "visible", "generation": ev.Message["generation"]}))
	check(t, <-done)
	if !g.Allowed() {
		t.Fatal("not entered")
	}
	close(lost)
	if g.Allowed() || g.Ready() {
		t.Fatal("lost indicator still allowed")
	}
	select {
	case <-g.stopped:
	case <-time.After(time.Second):
		t.Fatal("not latched")
	}
	if g.Enter(t.Context(), "peer-1", "node.status") == nil {
		t.Fatal("reopened stale gate")
	}
}

func TestGateFailures(t *testing.T) {
	for _, reason := range []string{"missing", "probe", "timeout", "session", "headless", "wrong_nonce", "wrong_session"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var count atomic.Int32
				r := registration(t, &count)
				lost := make(chan struct{})
				r.SessionDone = lost
				var g *Gate
				var err error
				switch reason {
				case "missing":
					g, err = NewGate(r)
				case "headless":
					r.AdminHeadless = true
					r.Verifier = nil
					r.Credentials.LaunchNonce = ""
					r.NoGraphicalSession = func() bool { return true }
					g, err = NewGate(r)
					check(t, err)
					check(t, g.Enter(t.Context(), "peer_1", ""))
					if !g.Allowed() {
						t.Fatal("headless unavailable")
					}
					close(lost)
					synctest.Wait()
				case "wrong_nonce", "wrong_session":
					g, err = NewGate(r)
					check(t, err)
					a, b := configs("api")
					a.Role = RoleDesktop
					b.Peer = a.Role
					b.Indicator = g
					a.PrivateNonce = r.Credentials.LaunchNonce
					if reason == "wrong_nonce" {
						a.PrivateNonce, _ = GenerateNonce()
					} else {
						g.reg.Credentials.SessionID++
					}
					x, y := net.Pipe()
					go func() { _, _ = Open(t.Context(), memory{x, "api"}, a) }()
					if _, err := Open(t.Context(), memory{y, "api"}, b); err == nil {
						t.Fatal("unregistered identity")
					}
				default:
					if reason == "probe" {
						r.Probe = func(context.Context) error { return ErrAuth }
					}
					g, _ = indicator(t, r)
					if reason == "session" {
						close(lost)
						synctest.Wait()
					}
				}
				check(t, err)
				if g.Enter(t.Context(), "peer_1", "") == nil || g.Allowed() {
					t.Fatal("fail open")
				}
				synctest.Wait()
				if count.Load() != 1 {
					t.Fatal("pause count", count.Load())
				}
			})
		})
	}
}

func TestBCSessionFreeze(t *testing.T) {
	for _, kind := range []LinkKind{LinkB, LinkC} {
		t.Run(string(kind), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var count atomic.Int32
				parent := &Session{Freeze: func(uint64) { count.Add(1) }}
				child := &Session{}
				for i, state := range []SessionState{StateLocked, StateGone, StatePaused, "disconnect"} {
					a, b := configs("")
					g := uint64(i + 1)
					a.Link, b.Link = kind, kind
					a.Role = RoleDaemon
					a.Peer = RoleAgent
					if kind == LinkC {
						a.Peer = RoleGUI
						a.PrivateNonce, _ = GenerateNonce()
						b.PrivateNonce = a.PrivateNonce
					}
					b.Role, b.Peer = a.Peer, a.Role
					a.Session, b.Session = parent, child
					a.Generation, b.Generation = g, g
					x, y := pair(t, a, b)
					if parent.claim(g) || parent.Ready(g) {
						t.Fatal("duplicate registration")
					}
					check(t, y.State(StateReady))
					synctest.Wait()
					if !parent.Ready(g) {
						t.Fatal("not ready")
					}
					token, _ := GenerateNonce()
					req := request("gui.capture", Object{"window": "w1", "stream": token})
					req["generation"] = g + 1
					if _, err := x.Call(req); err == nil {
						t.Fatal("wrong generation")
					}
					req["generation"] = g
					req["target"] = "alias"
					if _, err := x.Call(req); err == nil {
						t.Fatal("forwarded")
					}
					req["target"] = "local"
					pending, err := x.Call(req)
					check(t, err)
					_, err = y.Accept(t.Context())
					check(t, err)
					if state == "disconnect" {
						y.Close()
					} else {
						check(t, y.State(state))
					}
					<-x.Done()
					<-y.Done()
					if pending.Context().Err() == nil || parent.Ready(g) || parent.claim(g) || count.Load() != int32(i+1) {
						t.Fatal("lease retained")
					}
				}
			})
		})
	}
}
