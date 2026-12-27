package transport

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/identity"
	p "octact/core/internal/protocol"
)

type fakeVault [32]byte

func (v fakeVault) Unlock(string, bool) ([32]byte, error) { return v, nil }

type local struct {
	pin, uri string
	route    atomic.Bool
	hide     bool
}

func (g *local) Allow(op, name, fp string, scopes []string, epoch, generation uint64) bool {
	return epoch == 1 && (op != "outbound" || g.route.Load() && name == "bench" && fp == g.pin) &&
		(!slices.Contains(scopes, "exec") || op == "revoke")
}
func (g *local) Reveal(_ context.Context, uri string) error {
	g.uri = uri
	if g.hide {
		return auth
	}
	return nil
}
func (g *local) Confirm(context.Context, string) (string, error) { return g.pin, nil }

type fixture struct {
	t      *testing.T
	a, b   *Node
	ga, gb *local
	ln     *net.TCPListener
	offset atomic.Int64
	dirs   [2]string
	keys   [2]fakeVault
}

func (f *fixture) now() time.Time { return time.Now().Add(time.Duration(f.offset.Load())) }
func (f *fixture) start(create bool) {
	for i, g := range []*local{f.ga, f.gb} {
		if create {
			f.dirs[i] = f.t.TempDir()
			rand.Read(f.keys[i][:])
		}
		s, err := identity.Open(f.dirs[i], f.keys[i], create, f.now())
		if err != nil {
			f.t.Fatal(err)
		}
		n, err := New(s, g, []string{"controller", "target"}[i], f.now)
		if err != nil || n.Activate(1) != nil {
			f.t.Fatal("activate")
		}
		f.t.Cleanup(func() { n.Stop(); s.Close() })
		if i == 0 {
			f.a = n
		} else {
			f.b = n
		}
	}
	f.ga.pin = f.b.store.Fingerprint()
}
func setup(t *testing.T) *fixture {
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f := &fixture{t: t, ln: ln, ga: &local{}, gb: &local{}}
	f.start(true)
	return f
}

func (f *fixture) invite() string {
	f.t.Helper()
	if err := f.b.Invite(f.t.Context(), []string{f.ln.Addr().String()}, []string{"readonly"}); err != nil {
		f.t.Fatal(err)
	}
	return f.gb.uri
}

type accepted struct {
	s   *Session
	err error
}

func (f *fixture) accept() <-chan accepted {
	ch := make(chan accepted, 1)
	b := f.b
	go func() {
		c, err := f.ln.AcceptTCP()
		if err != nil {
			ch <- accepted{nil, err}
			return
		}
		s, err := b.Accept(f.t.Context(), c)
		ch <- accepted{s, err}
	}()
	return ch
}

func waitFor(t *testing.T, predicate func() bool) {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for !predicate() {
		if time.Now().After(until) {
			t.Fatal("condition timed out")
		}
		time.Sleep(time.Millisecond)
	}
}
func (f *fixture) pending() Pending {
	var a Pending
	waitFor(f.t, func() bool { var ok bool; a, ok = f.b.Pending(); return ok })
	return a
}

func (f *fixture) pair() {
	f.t.Helper()
	uri := f.invite()
	server := f.accept()
	client := make(chan error, 1)
	go func() { client <- f.a.Pair(f.t.Context(), "bench", uri) }()
	view := f.pending()
	if view.FP != f.a.store.Fingerprint() || view.Name != "controller" || !slices.Equal(view.Scopes, []string{"readonly"}) {
		f.t.Fatal("wrong view")
	}
	if err := f.b.Decide(view, f.a.store.Fingerprint(), true); err != nil {
		f.t.Fatal(err)
	}
	x, y := <-server, <-client
	if x.s != nil || x.err != nil || y != nil {
		f.t.Fatalf("pair: %v %v", x.err, y)
	}
	f.t.Log("pair ALPN octact-pair/1 | mutual TLS 1.3 | control 1 | approved readonly | closed")
}
func (f *fixture) connect() (*Session, *Session) {
	f.t.Helper()
	f.ga.route.Store(true)
	server := f.accept()
	a, err := f.a.Connect(f.t.Context(), "bench")
	if err != nil {
		f.t.Fatal(err)
	}
	x := <-server
	if x.err != nil || x.s == nil {
		f.t.Fatal("accept", x.err)
	}
	b := x.s
	f.t.Cleanup(func() { a.Close(); b.Close() })
	if a.control.StreamID() != 1 || b.control.StreamID() != 1 || !a.valid() || !b.valid() {
		f.t.Fatal("control")
	}
	f.t.Log("session ALPN octact/1 | mutual TLS 1.3 | control 1 | hello A then B")
	return a, b
}

func TestDirectionalRestartAndRevoke(t *testing.T) {
	f := setup(t)
	if _, err := f.a.Connect(t.Context(), "bench"); err != denied {
		t.Fatal("unpaired")
	}
	f.pair()
	if _, err := f.a.Connect(t.Context(), "bench"); err != denied {
		t.Fatal("implicit route")
	}
	f.a.Stop()
	f.b.Stop()
	f.a.store.Close()
	f.b.store.Close()
	f.start(false)
	if len(f.a.in.Peers)+len(f.b.out.Peers) != 0 || len(f.a.out.Peers) != 1 || len(f.b.in.Peers) != 1 {
		t.Fatal("direction")
	}
	if _, err := f.b.Connect(t.Context(), "controller"); err != denied {
		t.Fatal("reverse")
	}
	a, b := f.connect()
	if len(a.Methods())+len(b.Methods()) != 0 {
		t.Fatal("business enabled")
	}
	if err := f.b.Revoke(f.a.store.Fingerprint()); err != nil {
		t.Fatal(err)
	}
	awaitDone(t, a, b)
	if a.valid() || b.valid() {
		t.Fatal("stale lease")
	}
	server := f.accept()
	if _, err := f.a.Connect(t.Context(), "bench"); err == nil {
		t.Fatal("revoked handshake")
	}
	if x := <-server; x.err == nil {
		t.Fatal("accepted revoked client")
	}
	if f.a.Forget("bench") != nil || len(f.a.out.Peers) != 0 {
		t.Fatal("forget")
	}
	f.pair()
	a2, b2 := f.connect()
	if a2.peer.Generation <= a.peer.Generation || b2.peer.Generation <= b.peer.Generation || a.valid() || b.valid() {
		t.Fatal("generation")
	}
	if f.a.Forget("bench") != nil {
		t.Fatal("forget live")
	}
	awaitDone(t, a2, b2)
	if len(f.b.in.Peers) != 1 {
		t.Fatal("forget changed inbound")
	}
}
func awaitDone(t *testing.T, sessions ...*Session) {
	t.Helper()
	for _, s := range sessions {
		select {
		case <-s.Done():
		case <-time.After(3 * time.Second):
			t.Fatal("session leaked")
		}
		if len(s.streams) != 0 || len(s.waiting) != 0 || len(s.calls) != 0 {
			t.Fatal("resources not released")
		}
	}
}

func TestInvitationLifecycle(t *testing.T) {
	f := setup(t)
	ep := []string{f.ln.Addr().String()}
	if f.b.Invite(t.Context(), ep, []string{"readonly", "exec"}) == nil {
		t.Fatal("expanded")
	}
	f.gb.hide = true
	if f.b.Invite(t.Context(), ep, []string{"readonly"}) == nil {
		t.Fatal("hidden invitation")
	}
	f.gb.hide = false
	uri := f.invite()
	for _, bad := range []string{uri + "#", uri + "&tok=x", uri + "&x=x", strings.Replace(uri, "127.0.0.1", "8.8.8.8", 1), uri + strings.Repeat("x", 2048)} {
		if _, _, err := parseInvite(bad); err == nil {
			t.Fatal("URI")
		}
	}
	_, tok, _ := parseInvite(uri)
	claim := func() (*approval, error) {
		return f.b.consume(t.Context(), f.a.store.Fingerprint(), p.Object{"tok": tok, "client_name": "controller", "client_os": "windows"}, f.now().Add(time.Minute))
	}
	f.invite()
	if _, err := claim(); err != used {
		t.Fatal("regenerated")
	}
	_, tok, _ = parseInvite(f.gb.uri)
	f.b.Withdraw()
	if _, err := claim(); err != used {
		t.Fatal("withdrawn")
	}
	_, tok, _ = parseInvite(f.invite())
	f.offset.Add(int64(300 * time.Second))
	if _, err := claim(); err != expired {
		t.Fatal("expired")
	}
	_, tok, _ = parseInvite(f.invite())
	claims := make(chan error, 20)
	for range 20 {
		go func() { _, err := claim(); claims <- err }()
	}
	wins := 0
	for range 20 {
		switch <-claims {
		case nil:
			wins++
		case used:
		default:
			t.Fatal("wrong claim error")
		}
	}
	if wins != 1 || f.b.Invite(t.Context(), ep, []string{"readonly"}) != busy {
		t.Fatal("exclusive consumption")
	}
	if f.b.Decide(f.pending(), "", false) != auth {
		t.Fatal("approval closed")
	}
	if _, err := claim(); err != used {
		t.Fatal("refunded")
	}
	_, tok, _ = parseInvite(f.invite())
	if _, err := claim(); err != nil {
		t.Fatal(err)
	}
	f.b.Stop()
	if _, ok := f.b.Pending(); ok {
		t.Fatal("pause")
	}
	if _, err := claim(); err != used {
		t.Fatal("pause refunded")
	}
}

func TestPairReplyRequiresEnd(t *testing.T) {
	for _, extra := range []bool{false, true} {
		client, server := net.Pipe()
		done := make(chan error, 1)
		go func() {
			defer client.Close()
			_, err := readPairReply(client, time.Now().Add(firstWait), nil, time.Now(), nil)
			done <- err
		}()
		if err := p.WriteControl(server, []byte("{}")); err != nil {
			t.Fatal(err)
		}
		// An unbuffered write can finish only if the reader checked for EOF.
		if extra {
			if _, err := server.Write([]byte{1}); err != nil {
				t.Fatal(err)
			}
		}
		server.Close()
		if err := receive(t, done); extra && err != auth || !extra && err != nil {
			t.Fatal("pair reply termination", extra, err)
		}
	}
}

func TestRejectWrongPinAndAbort(t *testing.T) {
	f := setup(t)
	uri := f.invite()
	real := f.ga.pin
	f.ga.pin = randomID()
	if f.a.Pair(t.Context(), "bench", uri) != auth {
		t.Fatal("no independent verification")
	}
	bad := strings.Replace(uri, real, f.ga.pin, 1)
	server := f.accept()
	if f.a.Pair(t.Context(), "bench", bad) == nil || (<-server).err == nil {
		t.Fatal("TLS pin mismatch")
	}
	f.ga.pin = real
	for _, op := range []string{"wrong-fp", "close", "disconnect", "expiry"} {
		uri = f.invite()
		server = f.accept()
		ctx, cancel := context.WithCancel(t.Context())
		result := make(chan error, 1)
		go func() { result <- f.a.Pair(ctx, "bench", uri) }()
		a := f.pending()
		switch op {
		case "disconnect":
			cancel()
		case "expiry":
			f.offset.Add(int64(301 * time.Second))
			if f.b.Decide(a, a.FP, true) != expired {
				t.Fatal("late approval")
			}
		default:
			if f.b.Decide(a, randomID(), op == "wrong-fp") != auth {
				t.Fatal("approval")
			}
		}
		x, y := <-result, <-server
		cancel()
		if x == nil || y.err == nil || len(f.b.in.Peers)+len(f.a.out.Peers) != 0 {
			t.Fatal(op)
		}
		if _, ok := f.b.Pending(); ok {
			t.Fatal("pending leak")
		}
	}
}

func TestTLSRejectsUnknownAndMissingCertificates(t *testing.T) {
	f := setup(t)
	for _, mode := range []string{"unknown", "missing", "wrong-alpn", "pair-closed", "old-tls"} {
		server := f.accept()
		conn, err := net.Dial("tcp", f.ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		cfg := f.a.config(sessionALPN, func(fp string) error {
			if fp != f.ga.pin {
				return auth
			}
			return nil
		})
		switch mode {
		case "missing":
			cfg.Certificates = nil
		case "wrong-alpn":
			cfg.NextProtos = []string{"other"}
		case "pair-closed":
			cfg.NextProtos = []string{pairALPN}
		case "old-tls":
			cfg.MinVersion = tls.VersionTLS12
			cfg.MaxVersion = tls.VersionTLS12
		}
		client := tls.Client(conn, cfg)
		client.HandshakeContext(t.Context())
		conn.Close()
		if x := <-server; x.err != auth {
			t.Fatal(mode)
		}
	}
}
