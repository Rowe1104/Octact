//go:build octact_native

package node

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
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
	"octact/core/internal/mcp"
	"octact/core/internal/protocol"
)

// Failures must not print cards, reply bodies, node names or addresses.
func inviteCall(t *testing.T, rt localapi.Runtime, action, input, wantErr string) string {
	t.Helper()
	key := "peer"
	if action == "invite_redeem" || action == "invite_recover" {
		key = "card"
	}
	data, _ := json.Marshal(result{key: input})
	body, err := rt.Call(t.Context(), "cli", action, data)
	if err != nil {
		if wantErr == "" || err.Error() != wantErr {
			t.Fatalf("unexpected %s failure: %v", action, err)
		}
		return ""
	}
	if wantErr != "" {
		t.Fatalf("%s unexpectedly succeeded", action)
	}
	var reply result
	if json.Unmarshal(body, &reply) != nil {
		t.Fatal("malformed local reply")
	}
	if action == "invite_issue" {
		if len(reply) != 1 {
			t.Fatal("extra issuance fields")
		}
		card, _ := reply["card"].(string)
		return card
	}
	if strings.Contains(string(body), "octact://") || reply["token"] != nil {
		t.Fatal("credential in local reply")
	}
	if action == "invite_status" && reply["node_id"] != input {
		t.Fatal("wrong status identity")
	}
	return string(body)
}

func TestInviteLifecycle(t *testing.T) {
	a, ra, _ := launch(t)
	b, rb, _ := launch(t)
	c, rc, _ := launch(t)
	aid, bid, cid := a.store.Settings().NodeID, b.store.Settings().NodeID, c.store.Settings().NodeID
	before := func(e *Engine) []byte {
		t.Helper()
		var raw []byte
		for _, name := range []string{"config.json", "hosts.json"} {
			b, err := os.ReadFile(filepath.Join(e.dir, name))
			if err != nil {
				t.Fatal(err)
			}
			raw = append(raw, b...)
		}
		return raw
	}
	if err := b.store.Update(func(v *config.Settings) { v.Name = "节点 🐙 + 50%" }); err != nil {
		t.Fatal(err)
	}
	// Even a valid saved legacy path to the same node must not be tried.
	legacy := b.store.Settings().LANCode(b.addr)
	if _, err := a.store.AddCode(legacy, "legacy"); err != nil {
		t.Fatal(err)
	}
	aa, bb := before(a), before(b)
	card := inviteCall(t, rb, "invite_issue", aid, "")
	i, err := config.ParseInvite(card, aid, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	inviteCall(t, ra, "invite_redeem", legacy, "ERR_AUTH")
	inviteCall(t, rc, "invite_redeem", card, "ERR_AUTH")
	inviteCall(t, ra, "invite_recover", card, "ERR_AUTH")
	inviteCall(t, ra, "invite_status", bid, "ERR_NOT_FOUND")
	inviteCall(t, ra, "invite_redeem", card, "")
	inviteCall(t, ra, "invite_redeem", card, "ERR_AUTH")
	inviteCall(t, rb, "invite_status", aid, "ERR_NOT_FOUND")
	status := inviteCall(t, ra, "invite_status", bid, "")
	var st protocol.PeerStatus
	want, err := b.localStatus()
	if err != nil || json.Unmarshal([]byte(status), &st) != nil || st != want.peerStatus {
		t.Fatal("incomplete or wrong snapshot")
	}
	g, ok := a.invites.(*invitations).Outbound(bid)
	if !ok {
		t.Fatal("missing grant")
	}
	inviteCall(t, ra, "invite_forget", bid, "")
	inviteCall(t, ra, "invite_status", bid, "ERR_NOT_FOUND")
	inviteCall(t, ra, "invite_recover", card, "")
	if kept, ok := a.invites.(*invitations).Outbound(bid); !ok || kept != g {
		t.Fatal("recovery issued another grant")
	}

	reverse := inviteCall(t, ra, "invite_issue", bid, "")
	inviteCall(t, rb, "invite_redeem", reverse, "")
	other := inviteCall(t, rb, "invite_issue", cid, "")
	inviteCall(t, rc, "invite_redeem", other, "")
	next := inviteCall(t, rb, "invite_issue", aid, "")
	inviteCall(t, ra, "invite_status", bid, "ERR_AUTH")
	inviteCall(t, ra, "invite_recover", card, "ERR_AUTH")
	inviteCall(t, rb, "invite_status", aid, "")
	inviteCall(t, rc, "invite_status", bid, "")
	inviteCall(t, ra, "invite_redeem", next, "")
	fresh, _ := a.invites.(*invitations).Outbound(bid)
	if fresh.Token == g.Token || fresh.ID == g.ID {
		t.Fatal("grant was not rotated")
	}
	inviteCall(t, ra, "invite_status", bid, "")
	inviteCall(t, rb, "invite_revoke", aid, "")
	inviteCall(t, ra, "invite_status", bid, "ERR_AUTH")
	inviteCall(t, ra, "invite_recover", next, "ERR_AUTH")
	if !bytes.Equal(aa, before(a)) || !bytes.Equal(bb, before(b)) || len(b.store.Hosts()) != 0 || len(a.cache) != 0 {
		t.Fatal("legacy state or pool touched")
	}
	pending := inviteCall(t, rb, "invite_issue", aid, "")
	if _, err = rb.Call(t.Context(), "cli", "reset_token", nil); err != nil {
		t.Fatal(err)
	}
	inviteCall(t, ra, "invite_redeem", pending, "ERR_AUTH")
	inviteCall(t, rc, "invite_status", bid, "ERR_AUTH")
	inviteCall(t, rb, "invite_status", aid, "")

	for _, e := range []*Engine{a, b, c} {
		log, err := e.log.Export(audit.Filter{}, "jsonl")
		if err != nil || !strings.Contains(log, "invite_status") {
			t.Fatal("missing invitation audit")
		}
		for _, secret := range []string{"octact://", "PRIVATE KEY", i.Secret, g.Token, fresh.Token, ra.Token, rb.Token, rc.Token,
			e.store.Settings().Token, e.store.Settings().MeshSecret, b.addr} {
			if strings.Contains(log, secret) {
				t.Fatal("credential or endpoint in audit")
			}
		}
	}
	t.Log("A→B, B→A and C→B independent. Complete UTF-8 status, rotation, revoke, forget, reset and audit verified")
}

// Direct TLS requests exercise server enforcement independently of CLI checks.
func inviteHTTP(ctx context.Context, caller, target *Engine, method, path string, h http.Header) (int, error) {
	cfg := pinnedTLSConfig(target.store.Settings().NodeID)
	if caller != nil {
		cfg.Certificates = []tls.Certificate{caller.store.Certificate()}
	}
	tr := &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, method, "https://"+target.addr+path, nil)
	if err != nil {
		return 0, err
	}
	req.Header = h.Clone()
	r, err := tr.RoundTrip(req)
	if err != nil {
		return 0, err
	}
	defer r.Body.Close()
	if r.TLS == nil || r.TLS.Version != tls.VersionTLS13 || r.TLS.DidResume {
		return 0, protocol.ErrAuth
	}
	_, err = io.Copy(io.Discard, r.Body)
	return r.StatusCode, err
}

func TestInvitePeerBoundaries(t *testing.T) {
	a, ra, _ := launch(t)
	b, rb, _ := launch(t)
	c, _, _ := launch(t)
	aid, bid, cid := a.store.Settings().NodeID, b.store.Settings().NodeID, c.store.Settings().NodeID
	card := inviteCall(t, rb, "invite_issue", aid, "")
	i, err := config.ParseInvite(card, aid, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	h := http.Header{}
	h.Set("Authorization", inviteScheme+i.Secret)
	h.Set(callerHeader, aid)
	h.Set(epochHeader, i.ID)
	h.Set(expiryHeader, strconv.FormatInt(i.Expires, 10))
	deny := func(caller *Engine, method, path string, headers http.Header) {
		t.Helper()
		status, err := inviteHTTP(t.Context(), caller, b, method, path, headers)
		if err != nil || status != http.StatusUnauthorized {
			t.Fatal("expected TLS authorization refusal", status)
		}
	}
	deny(nil, "POST", redeemPath, h)
	deny(c, "POST", redeemPath, h)
	h.Set(callerHeader, cid)
	deny(c, "POST", redeemPath, h)
	h.Set(callerHeader, aid)
	for _, name := range []string{callerHeader, epochHeader, expiryHeader, "Authorization"} {
		bad := h.Clone()
		bad.Add(name, h.Get(name))
		deny(a, "POST", redeemPath, bad)
	}
	bad := h.Clone()
	bad.Set("Authorization", inviteScheme+b.store.Settings().Token)
	deny(a, "POST", redeemPath, bad)
	deny(a, "POST", redeemPath+"?extra=1", h)
	deny(a, "GET", redeemPath, h)
	deny(a, "POST", receiptPath, h)
	var won, refused atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			status, err := inviteHTTP(t.Context(), a, b, "POST", redeemPath, h)
			if err == nil && status == 200 {
				won.Add(1)
			}
			if err == nil && status == 401 {
				refused.Add(1)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 || refused.Load() != 15 {
		t.Fatal("duplicate consumption or transport failure", won.Load(), refused.Load())
	}
	inviteCall(t, ra, "invite_recover", card, "")
	g, _ := a.invites.(*invitations).Outbound(bid)
	h.Del(expiryHeader)
	h.Set("Authorization", grantScheme+g.Token)
	deny(nil, "GET", grantStatusPath, h)
	deny(c, "GET", grantStatusPath, h)
	h.Set(callerHeader, cid)
	deny(c, "GET", grantStatusPath, h)
	h.Set(callerHeader, aid)
	deny(a, "POST", grantStatusPath, h)
	deny(a, "POST", "/v2/rpc/exec", h)
	deny(a, "POST", "/v2/rpc/invite_issue", h)
	deny(a, "GET", "/v2/status", h)
	h.Set("Authorization", "Bearer "+g.Token)
	deny(a, "GET", "/v2/status", h)
	h.Set("Authorization", "Bearer "+b.store.Settings().Token)
	deny(a, "GET", grantStatusPath, h)
	for _, token := range []string{i.Secret, b.store.Settings().Token, config.Secret()} {
		h.Set("Authorization", grantScheme+token)
		deny(a, "GET", grantStatusPath, h)
	}
	h.Set("Authorization", grantScheme+g.Token)
	h.Set(epochHeader, "old")
	deny(a, "GET", grantStatusPath, h)
	for _, action := range protocol.InviteMethods() {
		if mcp.Allowed(action) || isRemoteCallable(action) {
			t.Fatal("management method exposed")
		}
		for _, source := range []string{"mcp", "ui"} {
			if _, err := ra.Call(t.Context(), source, action, nil); err == nil || err.Error() != "ERR_UNAVAILABLE" {
				t.Fatal("unexpected local source allowed")
			}
		}
	}
	inviteCall(t, ra, "invite_status", bid, "")
	t.Log("16 independent TLS 1.3 redemptions: 1 accepted, 15 denied. Certificate, epoch, header and RPC boundaries verified")
}

func TestInviteLostReceipt(t *testing.T) {
	a, ra, _ := launch(t)
	b, rb, _ := launch(t)
	aid, bid := a.store.Settings().NodeID, b.store.Settings().NodeID
	card := inviteCall(t, rb, "invite_issue", aid, "")
	var redemptions, receipts atomic.Int32
	// Same pinned issuer and real handler. Drop only the first reply after
	// committing, then serve the separately addressed receipt and status.
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case redeemPath:
			redemptions.Add(1)
			sink := httptest.NewRecorder()
			b.handlePeer(sink, r)
			if sink.Code != 200 {
				t.Error("exchange not committed")
			}
			panic(http.ErrAbortHandler)
		case receiptPath:
			receipts.Add(1)
		}
		b.handlePeer(w, r)
	}))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequestClientCert, Certificates: []tls.Certificate{b.store.Certificate()}}
	srv.StartTLS()
	defer srv.Close()
	a.dialer.LANDial = func(ctx context.Context, addr string) (net.Conn, error) {
		if addr != b.addr {
			t.Error("unexpected target")
			return nil, net.ErrClosed
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}
	inviteCall(t, ra, "invite_redeem", card, "ERR_OUTCOME_UNKNOWN")
	inviteCall(t, ra, "invite_status", bid, "ERR_NOT_FOUND")
	inviteCall(t, ra, "invite_recover", card, "")
	inviteCall(t, ra, "invite_status", bid, "")
	if redemptions.Load() != 1 || receipts.Load() != 1 {
		t.Fatal("replay after uncertain delivery")
	}
	t.Log("lost committed response: exactly one redeem, explicit authenticated receipt lookup, successful status")
}

func TestInviteIssuerChecks(t *testing.T) {
	a, ra, _ := launch(t)
	b, rb, _ := launch(t)
	aid, bid := a.store.Settings().NodeID, b.store.Settings().NodeID
	card := inviteCall(t, rb, "invite_issue", aid, "")
	i, err := config.ParseInvite(card, aid, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var requests, dials, mode atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch mode.Load() {
		case 0:
			b.handlePeer(w, r)
		case 1:
			status, err := b.localStatus()
			if err != nil {
				t.Error("status")
			}
			status.NodeID = aid
			raw, _ := json.Marshal(status.peerStatus)
			w.Write(raw)
		case 2:
			w.Write([]byte(`{"node_id":"` + bid + `"}`))
		case 3:
			w.Header().Set("Location", "https://"+a.addr+grantStatusPath)
			w.WriteHeader(http.StatusTemporaryRedirect)
		case 4:
			sink := httptest.NewRecorder()
			b.handlePeer(sink, r)
			if sink.Code != http.StatusOK {
				t.Error("expected committed exchange")
			}
			raw, _ := json.Marshal(receipt{Issuer: aid, Peer: bid, ID: i.ID, Token: config.Secret()})
			w.Write(raw)
		}
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequestClientCert, Certificates: []tls.Certificate{b.store.Certificate()}}
	srv.StartTLS()
	defer srv.Close()
	a.dialer.LANDial = func(ctx context.Context, addr string) (net.Conn, error) {
		dials.Add(1)
		if addr != b.addr {
			t.Error("unexpected target")
			return nil, net.ErrClosed
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}
	bad := i
	bad.Issuer = config.NodeID([]byte("wrong issuer"))
	inviteCall(t, ra, "invite_redeem", bad.Code(), "ERR_AUTH")
	bad = i
	bad.Expires = time.Now().Unix()
	inviteCall(t, ra, "invite_redeem", bad.Code(), "ERR_AUTH")
	bad = i
	bad.TCP = "localhost:80"
	inviteCall(t, ra, "invite_redeem", bad.Code(), "ERR_AUTH")
	if requests.Load() != 0 || dials.Load() != 1 {
		t.Fatal("invalid card dial or credential sent before pin")
	}
	inviteCall(t, ra, "invite_redeem", card, "")
	for j, code := range []string{"ERR_AUTH", "ERR_IO", "ERR_IO"} {
		mode.Store(int32(j + 1))
		inviteCall(t, ra, "invite_status", bid, code)
	}
	if dials.Load() != 5 || requests.Load() != 4 || len(a.cache) != 0 {
		t.Fatal("unexpected retry, redirect or fallback")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := a.invites.(*invitations).receive(ctx, i, false); err != protocol.ErrCancelled || dials.Load() != 5 {
		t.Fatal("cancelled redemption dialed")
	}
	mode.Store(4)
	card = inviteCall(t, rb, "invite_issue", aid, "")
	inviteCall(t, ra, "invite_redeem", card, "ERR_OUTCOME_UNKNOWN")
	mode.Store(0)
	inviteCall(t, ra, "invite_recover", card, "")
	if requests.Load() != 6 {
		t.Fatal("unexpected replay after malformed receipt")
	}
	t.Log("wrong issuer disclosed no HTTP request. Expiry, implicit destination, mismatched and partial status, redirect and cancellation denied")
}

type pausedOverview struct {
	fixture
	entered, release chan struct{}
}

func (h *pausedOverview) Overview(dir string) (uint64, uint64, uint64, uint64, error) {
	close(h.entered)
	<-h.release
	return h.fixture.Overview(dir)
}

func TestInviteConcurrentRevoke(t *testing.T) {
	a, ra, _ := launch(t)
	h := &pausedOverview{entered: make(chan struct{}), release: make(chan struct{})}
	b, rb, _ := launchWithHost(t, h)
	aid, bid := a.store.Settings().NodeID, b.store.Settings().NodeID
	inviteCall(t, ra, "invite_redeem", inviteCall(t, rb, "invite_issue", aid, ""), "")
	release := sync.OnceFunc(func() { close(h.release) })
	defer release()
	done := make(chan error, 1)
	go func() {
		input, _ := json.Marshal(result{"peer": bid})
		_, err := ra.Call(t.Context(), "cli", "invite_status", input)
		done <- err
	}()
	select {
	case <-h.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("overview not started")
	}
	inviteCall(t, rb, "invite_revoke", aid, "")
	release()
	if err := <-done; err == nil || err.Error() != "ERR_AUTH" {
		t.Fatal("status delivered after revocation")
	}
}

func TestInviteIsolation(t *testing.T) {
	e, _, _ := launch(t)
	if err := e.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	// An invalid pairing snapshot must not be opened by independent stdio.
	p := filepath.Join(e.dir, "pairings-v1.json")
	if err := os.WriteFile(p, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	stdio := New(fixture{}, e.dir, "test")
	if err := stdio.ServeMCP(t.Context(), io.NopCloser(strings.NewReader("")), io.Discard); err != nil || stdio.invites != nil || stdio.server != nil {
		t.Fatal("standalone stdio opened pairing state or listener")
	}
	if err := New(fixture{}, e.dir, "test").Start(t.Context()); err != config.ErrInvalid {
		t.Fatal("invalid snapshot ignored")
	}
	limited, rt, _ := launchWithHost(t, new(statusHost))
	if limited.invites != nil {
		t.Fatal("status-only adapter enabled invites")
	}
	if _, err := rt.Call(t.Context(), "cli", "invite_issue", nil); err == nil {
		t.Fatal("status-only runtime accepted invite")
	}
	for _, bind := range []string{"0.0.0.0:7680", "[::]:7680", "localhost:7680", "[::ffff:127.0.0.1]:7680", "[::1%lo0]:7680"} {
		e.boundConfig = bind
		if service, err := e.openInvites(); err != nil || service != nil {
			t.Fatal("non-explicit loopback bind reached pairing store")
		}
	}
}

func TestInviteLocalBoundary(t *testing.T) {
	e, rt, _ := launch(t)
	peer := config.NodeID([]byte("synthetic"))
	card := inviteCall(t, rt, "invite_issue", peer, "")
	for _, tc := range []struct{ source, version []string }{
		{[]string{"cli"}, nil},
		{[]string{"cli"}, []string{"0"}},
		{[]string{"cli", "cli"}, []string{"1"}},
		{[]string{"cli"}, []string{"1", "1"}},
	} {
		req, err := http.NewRequestWithContext(t.Context(), "POST", "http://"+rt.Addr+"/v2/invite_revoke",
			strings.NewReader("{\"peer\":\""+peer+"\"}"))
		if err != nil {
			t.Fatal("building test request")
		}
		req.Header.Set("Authorization", "Bearer "+rt.Token)
		req.Header.Set("Content-Type", "application/json")
		for _, v := range tc.source {
			req.Header.Add("X-Octact-Source", v)
		}
		for _, v := range tc.version {
			req.Header.Add("X-Octact-Invite-API", v)
		}
		tr := &http.Transport{DisableKeepAlives: true}
		res, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal("local request failed")
		}
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Fatal("unsupported client accepted")
		}
	}
	i, err := config.ParseInvite(card, peer, time.Now())
	if err != nil {
		t.Fatal("invalid card")
	}
	if _, err = e.invites.(*invitations).Exchange(i, false); err != nil {
		t.Fatal("denied request changed pairing state")
	}

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		calls.Add(1)
		panic(http.ErrAbortHandler)
	}))
	defer srv.Close()
	client := localapi.Runtime{Addr: srv.Listener.Addr().String()}
	for _, action := range protocol.InviteMethods() {
		want := "ERR_OUTCOME_UNKNOWN"
		if action == "invite_status" {
			want = "ERR_NODE_UNREACHABLE"
		}
		before := calls.Load()
		if _, err = client.Call(t.Context(), "cli", action, nil); err == nil || err.Error() != want || calls.Load() != before+1 {
			t.Fatal("lost local reply misreported or replayed", action)
		}
	}
}
