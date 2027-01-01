//go:build octact_native

package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/protocol"
	"octact/core/internal/transport"
)

type inviteInstance struct {
	dir, id, addr string
}

func reserveInvite(t *testing.T) (inviteInstance, net.Listener) {
	t.Helper()
	dir := t.TempDir()
	s, err := config.Open(fixture{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	id := s.Settings().NodeID
	if s.Close() != nil {
		t.Fatal("close")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal("loopback")
	}
	t.Cleanup(func() { ln.Close() })
	return inviteInstance{dir, id, ln.Addr().String()}, ln
}

func (v inviteInstance) start(t *testing.T, peer inviteInstance) (*Engine, localapi.Runtime) {
	t.Helper()
	return v.startWithHost(t, peer, fixture{})
}

func (v inviteInstance) startWithHost(t *testing.T, peer inviteInstance, host Native) (*Engine, localapi.Runtime) {
	t.Helper()
	e := New(host, v.dir, "test")
	if err := e.StartInviteTCP(t.Context(), v.addr, peer.addr, peer.id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := e.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	rt, err := localapi.Client(host, v.dir)
	if err != nil || e.addr != v.addr || e.store.Settings().NodeID != v.id || e.invites == nil || e.endpoint == nil ||
		e.mesh != nil || e.direct != nil || e.networkPort() != nil || e.dialer.MeshAvailable() {
		t.Fatal("unexpected stack or endpoint")
	}
	return e, rt
}

func TestInviteTCPIsolation(t *testing.T) {
	a, la := reserveInvite(t)
	b, lb := reserveInvite(t)
	c, trap := reserveInvite(t)
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		t.Setenv(key, "http://"+c.addr)
	}
	for _, bad := range []struct {
		local, remote, peer string
		want                error
	}{
		{"0.0.0.0:7680", b.addr, b.id, protocol.ErrParams},
		{a.addr, "[::]:7680", b.id, protocol.ErrParams},
		{a.addr, "localhost:7680", b.id, protocol.ErrParams},
		{a.addr, b.addr, a.id, protocol.ErrParams},
		{a.addr, b.addr, "", protocol.ErrParams},
		{a.addr, b.addr, b.id, protocol.ErrUnreachable}, // already occupied
	} {
		e := New(fixture{}, a.dir, "test")
		if err := e.StartInviteTCP(t.Context(), bad.local, bad.remote, bad.peer); err != bad.want || e.api != nil {
			t.Fatal("unsafe start or address substitution")
		}
	}
	if err := New(new(statusHost), a.dir, "test").StartInviteTCP(t.Context(), a.addr, b.addr, b.id); err != protocol.ErrParams {
		t.Fatal("limited node enabled")
	}
	lb.Close()
	be, rb := b.start(t, a)
	legacy := be.store.Settings().Code(b.addr)
	store, err := config.Open(fixture{}, a.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddCode(legacy, "legacy"); err != nil || store.Close() != nil {
		t.Fatal("legacy fixture")
	}
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(a.dir, name))
		if err != nil {
			t.Fatal("read fixture")
		}
		return data
	}
	cfg, hosts := read("config.json"), read("hosts.json")
	la.Close()
	ae, ra := a.start(t, b)
	for _, action := range []string{"hosts_list", "hosts_add", "connection_code", "settings_update", "exec", "fs_list", "tunnel_open"} {
		if _, err := ra.Call(t.Context(), "cli", action, nil); err == nil || err.Error() != protocol.ErrUnavailable.Error() {
			t.Fatal("ordinary dispatch", action)
		}
	}
	if _, err := ra.Call(t.Context(), "cli", "host_status", json.RawMessage(`{"host":"legacy"}`)); err == nil {
		t.Fatal("legacy status")
	}
	if err := New(fixture{}, a.dir, "test").ServeMCP(t.Context(), io.NopCloser(strings.NewReader("")), io.Discard); err == nil {
		t.Fatal("running endpoint exposed MCP")
	}
	card := inviteCall(t, rb, "invite_issue", a.id, "")
	i, err := config.ParseTCPInvite(card, a.id, time.Now())
	if err != nil || i.TCP != b.addr || i.PeerTCP != a.addr {
		t.Fatal("wrong pair")
	}
	var dials atomic.Int32
	dial := ae.dialer.LANDial
	ae.dialer.LANDial = func(ctx context.Context, addr string) (net.Conn, error) {
		dials.Add(1)
		if addr != b.addr {
			t.Error("unexpected destination")
			return nil, net.ErrClosed
		}
		return dial(ctx, addr)
	}
	inviteCall(t, rb, "invite_issue", c.id, "ERR_AUTH")
	inviteCall(t, ra, "invite_redeem", legacy, "ERR_AUTH")
	for _, change := range []func(*config.Invite){
		func(i *config.Invite) { i.Issuer = c.id },
		func(i *config.Invite) { i.Peer = c.id },
		func(i *config.Invite) { i.PeerTCP = c.addr },
		func(i *config.Invite) { i.TCP = c.addr },
		func(i *config.Invite) { i.PeerTCP = "" },
		func(i *config.Invite) { i.Expires = time.Now().Unix() },
	} {
		bad := i
		change(&bad)
		inviteCall(t, ra, "invite_redeem", bad.Code(), "ERR_AUTH")
		inviteCall(t, ra, "invite_recover", bad.Code(), "ERR_AUTH")
	}
	if dials.Load() != 0 {
		t.Fatal("mismatched invitation triggered a dial")
	}
	inviteCall(t, ra, "invite_redeem", card, "")
	inviteCall(t, ra, "invite_status", b.id, "")
	g, ok := ae.invites.(*invitations).Outbound(b.id)
	if !ok || g.PeerTCP != a.addr || g.TCP != b.addr {
		t.Fatal("missing grant")
	}
	next := inviteCall(t, rb, "invite_issue", a.id, "")
	inviteCall(t, ra, "invite_status", b.id, "ERR_AUTH")
	inviteCall(t, ra, "invite_recover", card, "ERR_AUTH")
	inviteCall(t, ra, "invite_redeem", next, "")
	fresh, ok := ae.invites.(*invitations).Outbound(b.id)
	if !ok || fresh.ID == g.ID || fresh.Token == g.Token {
		t.Fatal("reissue did not rotate the grant")
	}
	if be.invites.(*invitations).Accepts(a.id, config.Grant{ID: g.ID, Token: fresh.Token, InviteAddresses: g.InviteAddresses}) {
		t.Fatal("stale authorization epoch")
	}
	inviteCall(t, rb, "invite_revoke", a.id, "")
	inviteCall(t, ra, "invite_status", b.id, "ERR_AUTH")
	if dials.Load() != 6 || len(ae.cache) != 0 || !bytes.Equal(cfg, read("config.json")) || !bytes.Equal(hosts, read("hosts.json")) {
		t.Fatal("fallback, retry or legacy mutation")
	}
	for _, e := range []*Engine{ae, be} {
		data, err := e.log.Export(audit.Filter{}, "jsonl")
		if err != nil || !strings.Contains(data, "invite_status") {
			t.Fatal("audit")
		}
		for _, value := range []string{i.Secret, g.Token, fresh.Token, ra.Token, rb.Token, a.addr, b.addr, c.addr, e.store.Settings().Token, "octact://", "PRIVATE KEY"} {
			if strings.Contains(data, value) {
				t.Fatal("sensitive audit data")
			}
		}
	}
	tcp := trap.(*net.TCPListener)
	tcp.SetDeadline(time.Now().Add(40 * time.Millisecond))
	if conn, err := tcp.Accept(); err == nil {
		conn.Close()
		t.Fatal("proxy or other endpoint reached")
	} else if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("invalid trap")
	}
	moved, other := reserveInvite(t)
	if err := ae.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	// A changed source listener must not reuse even a properly pinned grant.
	other.Close()
	moved.dir, moved.id = a.dir, a.id
	changed, rt := moved.start(t, b)
	changed.dialer.LANDial = func(context.Context, string) (net.Conn, error) { t.Error("stale pair dial"); return nil, net.ErrClosed }
	inviteCall(t, rt, "invite_status", b.id, "ERR_AUTH")
	if err := changed.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Changing only the issuer address must fail before contacting it too.
	moved.id, moved.dir = b.id, b.dir
	changed, rt = a.start(t, moved)
	changed.dialer.LANDial = func(context.Context, string) (net.Conn, error) {
		t.Error("stale destination dial")
		return nil, net.ErrClosed
	}
	inviteCall(t, rt, "invite_status", b.id, "ERR_AUTH")
	if err := changed.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.dir, "pairings-v2.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	stdio := New(fixture{}, a.dir, "test")
	if err := stdio.ServeMCP(t.Context(), io.NopCloser(strings.NewReader("")), io.Discard); err != nil || stdio.invites != nil || stdio.server != nil || stdio.endpoint != nil || len(stdio.store.Hosts()) != 1 {
		t.Fatal("standalone snapshot read pairing state or lost legacy host")
	}
	if err := New(fixture{}, a.dir, "test").StartInviteTCP(t.Context(), a.addr, b.addr, b.id); err != config.ErrInvalid {
		t.Fatal("invalid pairing state ignored")
	}
	t.Log("wrong target, identity, expiry and source refused before dial; no proxy or legacy fallback; independent stdio ignores paired state")
}

func TestInviteTCPMutualTLS(t *testing.T) {
	a, la := reserveInvite(t)
	b, lb := reserveInvite(t)
	c, lc := reserveInvite(t)
	lb.Close()
	be, rb := b.start(t, a)
	la.Close()
	ae, ra := a.start(t, b)
	lc.Close()
	other, err := config.Open(fixture{}, c.dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	ce := &Engine{store: other}
	card := inviteCall(t, rb, "invite_issue", a.id, "")
	i, err := config.ParseTCPInvite(card, a.id, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	h := http.Header{}
	h.Set("Authorization", inviteScheme+i.Secret)
	h.Set(callerHeader, a.id)
	h.Set(peerTCPHeader, a.addr)
	h.Set(epochHeader, i.ID)
	h.Set(expiryHeader, strconv.FormatInt(i.Expires, 10))
	for _, caller := range []*Engine{nil, ce} {
		if status, err := inviteHTTP(t.Context(), caller, be, "POST", redeemPath, h); err == nil || status != 0 {
			t.Fatal("wrong or missing client certificate reached HTTP")
		}
	}
	for _, bad := range [][]string{nil, {a.addr, a.addr}, {c.addr}} {
		headers := h.Clone()
		headers.Del(peerTCPHeader)
		for _, addr := range bad {
			headers.Add(peerTCPHeader, addr)
		}
		if status, err := inviteHTTP(t.Context(), ae, be, "POST", redeemPath, headers); err != nil || status != 401 {
			t.Fatal("wrong client listener accepted")
		}
	}
	legacy := http.Header{}
	legacy.Set("Authorization", "Bearer "+be.store.Settings().Token)
	for _, path := range []string{"/v2/status", "/v2/rpc/exec", "/v2/rpc/invite_issue", "/v2/direct"} {
		method := http.MethodPost
		if path == "/v2/status" {
			method = http.MethodGet
		}
		if status, err := inviteHTTP(t.Context(), ae, be, method, path, legacy); err != nil || status != 404 {
			t.Fatal("old bearer reached peer route")
		}
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			input, _ := json.Marshal(result{"card": card})
			_, err := ra.Call(t.Context(), "cli", "invite_redeem", input)
			switch {
			case err == nil:
				wins.Add(1)
			case err.Error() == "ERR_BUSY", err.Error() == "ERR_AUTH":
			default:
				t.Error("unexpected concurrent redemption error")
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("expected a single winner")
	}
	inviteCall(t, ra, "invite_recover", card, "")
	inviteCall(t, ra, "invite_status", b.id, "")
	// Replace the stopped issuer at its exact address with another identity.
	if be.Stop(t.Context()) != nil {
		t.Fatal("stop")
	}
	c.addr = b.addr
	wrong, _ := c.start(t, a)
	inviteCall(t, ra, "invite_status", b.id, "ERR_AUTH")
	inviteCall(t, ra, "invite_recover", card, "ERR_AUTH")
	for _, action := range []string{"invite_status", "invite_recover"} {
		if events, err := wrong.log.Query(audit.Filter{Action: action}); err != nil || len(events) != 0 {
			t.Fatal("HTTP reached wrong issuer")
		}
	}
	if wrong.Stop(t.Context()) != nil {
		t.Fatal("stop")
	}
	_, rb = b.start(t, a)
	if _, err := rb.Call(t.Context(), "cli", "reset_token", nil); err != nil {
		t.Fatal(err)
	}
	inviteCall(t, ra, "invite_status", b.id, "ERR_AUTH")
	t.Log("mutual pins, dedicated listener, 16 concurrent redemptions with one winner, receipt recovery and reset verified")
}

// Cut the actual peer socket once the issuer has replaced its snapshot,
// before the HTTP handler can write a receipt.
type lostReceiptHost struct {
	fixture
	file string
	drop chan net.Conn
}

func (h *lostReceiptHost) Replace(temp, target string) error {
	if err := h.fixture.Replace(temp, target); err != nil {
		return err
	}
	if filepath.Base(target) == h.file {
		select {
		case c := <-h.drop:
			c.Close()
		default:
		}
	}
	return nil
}

func TestInviteTCPLostReceipt(t *testing.T) {
	a, la := reserveInvite(t)
	b, lb := reserveInvite(t)
	h := &lostReceiptHost{file: "pairings-v2.json", drop: make(chan net.Conn, 1)}
	la.Close()
	ae, ra := a.start(t, b)
	lb.Close()
	be, rb := b.startWithHost(t, a, h)
	card := inviteCall(t, rb, "invite_issue", a.id, "")
	var dials atomic.Int32
	dial := ae.dialer.LANDial
	ae.dialer.LANDial = func(ctx context.Context, addr string) (net.Conn, error) {
		c, err := dial(ctx, addr)
		if dials.Add(1) == 1 && err == nil {
			h.drop <- c
		}
		return c, err
	}
	inviteCall(t, ra, "invite_redeem", card, "ERR_OUTCOME_UNKNOWN")
	inviteCall(t, ra, "invite_status", b.id, "ERR_NOT_FOUND")
	if dials.Load() != 1 {
		t.Fatal("automatic retry after lost receipt")
	}
	_, rb = restartInviteNode(t, be)
	inviteCall(t, ra, "invite_recover", card, "")
	inviteCall(t, ra, "invite_status", b.id, "")
	inviteCall(t, rb, "invite_status", a.id, "ERR_NOT_FOUND")
	if dials.Load() != 3 {
		t.Fatal("unexpected dial count")
	}
	t.Log("one redemption, socket closed after rename, explicit receipt lookup and status after restart")
}

type invitePausedOverview struct {
	fixture
	entered, resume chan struct{}
}

func (h *invitePausedOverview) Overview(dir string) (uint64, uint64, uint64, uint64, error) {
	h.entered <- struct{}{}
	<-h.resume
	return h.fixture.Overview(dir)
}

// Pause after all three overviews so a concurrent revocation can finish
// while the final interface checks are still in progress.
type pausedInviteLink struct {
	invitePath
	pause           atomic.Bool
	entered, resume chan struct{}
}

func (p *pausedInviteLink) Available() bool {
	if p.pause.Load() {
		p.entered <- struct{}{}
		<-p.resume
	}
	return p.invitePath.Available()
}

func TestInviteTCPConcurrentRevoke(t *testing.T) {
	a, la := reserveInvite(t)
	b, lb := reserveInvite(t)
	la.Close()
	_, ra := a.start(t, b)
	lb.Close()
	tcp, err := transport.NewInviteTCP(b.addr, a.addr)
	if err != nil {
		t.Fatal(err)
	}
	testFinalInviteCheck(t, a, b, ra, &inviteEndpoint{peer: a.id, path: inviteTCP{tcp}, dialer: tcp.Dialer()})
}

func testFinalInviteCheck(t *testing.T, a, b inviteInstance, ra localapi.Runtime, ep *inviteEndpoint) {
	t.Helper()
	h := &invitePausedOverview{entered: make(chan struct{}, 4), resume: make(chan struct{})}
	release := sync.OnceFunc(func() { close(h.resume) })
	defer release()
	link := &pausedInviteLink{invitePath: ep.path, entered: make(chan struct{}, 4), resume: make(chan struct{})}
	finish := sync.OnceFunc(func() { close(link.resume) })
	defer finish()
	e := New(h, b.dir, "test")
	ep.path = link
	if err := e.start(t.Context(), startOptions{endpoint: ep}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := e.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	rb, err := localapi.Client(h, b.dir)
	if err != nil {
		t.Fatal(err)
	}
	card := inviteCall(t, rb, "invite_issue", a.id, "")
	inviteCall(t, ra, "invite_redeem", card, "")
	input, _ := json.Marshal(result{"peer": b.id})
	done := make(chan error, 3)
	for range 3 {
		go func() {
			_, err := ra.Call(t.Context(), "cli", "invite_status", input)
			done <- err
		}()
	}
	waitForThree := func(entered chan struct{}) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for range 3 {
			select {
			case <-entered:
			case <-deadline:
				t.Fatal("status calls did not reach the issuer")
			}
		}
	}
	waitForThree(h.entered)
	inviteCall(t, ra, "invite_status", b.id, "ERR_BUSY")
	link.pause.Store(true)
	release()
	waitForThree(link.entered)
	inviteCall(t, rb, "invite_revoke", a.id, "")
	link.pause.Store(false)
	finish()
	for range 3 {
		if err := <-done; err == nil || err.Error() != "ERR_AUTH" {
			t.Fatal("in-flight status survived revocation")
		}
	}
	inviteCall(t, ra, "invite_status", b.id, "ERR_AUTH")
}
