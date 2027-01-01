//go:build octact_native

package node

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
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

func reserveQUIC(t *testing.T) (inviteInstance, *net.UDPConn) {
	t.Helper()
	v, ln := reserveInvite(t)
	ln.Close()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal("UDP fixture")
	}
	t.Cleanup(func() { c.Close() })
	v.addr = c.LocalAddr().String()
	return v, c
}

func (v inviteInstance) startQUIC(t *testing.T, peer inviteInstance) (*Engine, localapi.Runtime) {
	t.Helper()
	h := new(nativeHost)
	t.Cleanup(func() {
		if h.calls.Load() != 0 {
			t.Error("unexpected platform network calls")
		}
	})
	return v.startQUICWithHost(t, peer, h)
}

func (v inviteInstance) startQUICWithHost(t *testing.T, peer inviteInstance, h Native) (*Engine, localapi.Runtime) {
	t.Helper()
	e := New(h, v.dir, "test")
	if err := e.StartInviteQUIC(t.Context(), v.addr, peer.addr, peer.id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if e.Stop(ctx) != nil {
			t.Error("QUIC shutdown")
		}
	})
	rt, err := localapi.Client(h, v.dir)
	if err != nil || e.addr != v.addr || e.endpoint == nil || e.endpoint.dialQUIC == nil || e.mesh != nil || e.direct != nil || e.dialer.LANDial != nil || e.dialer.MeshAvailable() {
		t.Fatal("unexpected stack")
	}
	return e, rt
}

func TestInviteQUICIsolation(t *testing.T) {
	a, la := reserveQUIC(t)
	b, lb := reserveQUIC(t)
	c, trap := reserveQUIC(t)
	for _, bad := range []struct {
		local, remote, id string
		want              error
	}{
		{"0.0.0.0:7680", b.addr, b.id, protocol.ErrParams},
		{a.addr, "localhost:7680", b.id, protocol.ErrParams},
		{a.addr, "127.0.0.1:0", b.id, protocol.ErrParams},
		{a.addr, b.addr, a.id, protocol.ErrParams},
		{a.addr, b.addr, "", protocol.ErrParams},
		{a.addr, b.addr, b.id, protocol.ErrUnreachable},
	} {
		e := New(fixture{}, a.dir, "test")
		if err := e.StartInviteQUIC(t.Context(), bad.local, bad.remote, bad.id); err != bad.want || e.api != nil {
			t.Fatal("invalid QUIC start")
		}
	}
	if err := New(new(statusHost), a.dir, "test").StartInviteQUIC(t.Context(), a.addr, b.addr, b.id); err != protocol.ErrParams {
		t.Fatal("limited host")
	}
	lb.Close()
	be, rb := b.startQUIC(t, a)
	legacy := be.store.Settings().Code(b.addr)
	store, err := config.Open(fixture{}, a.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddCode(legacy, "legacy"); err != nil || store.Close() != nil {
		t.Fatal("legacy fixture")
	}
	la.Close()
	ae, ra := a.startQUIC(t, b)
	if _, err := ra.Call(t.Context(), "cli", "host_status", json.RawMessage(`{"host":"legacy"}`)); err == nil {
		t.Fatal("old host dispatch")
	}
	if _, err := ra.Call(t.Context(), "mcp", "invite_status", nil); err == nil {
		t.Fatal("MCP reached invitations")
	}
	card := inviteCall(t, rb, "invite_issue", a.id, "")
	i, err := config.ParseQUICInvite(card, a.id, time.Now())
	if err != nil || i.UDP != b.addr || i.PeerUDP != a.addr {
		t.Fatal("QUIC card")
	}
	inviteCall(t, ra, "invite_redeem", legacy, "ERR_AUTH")
	for _, change := range []func(*config.Invite){
		func(v *config.Invite) { v.InviteAddresses = config.InviteAddresses{TCP: b.addr, PeerTCP: a.addr} },
		func(v *config.Invite) { v.UDP = c.addr },
		func(v *config.Invite) { v.PeerUDP = c.addr },
		func(v *config.Invite) { v.Issuer = c.id },
		func(v *config.Invite) { v.Peer = c.id },
	} {
		bad := i
		change(&bad)
		inviteCall(t, ra, "invite_redeem", bad.Code(), "ERR_AUTH")
		inviteCall(t, ra, "invite_recover", bad.Code(), "ERR_AUTH")
	}
	trap.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
	if _, _, err := trap.ReadFrom(make([]byte, 1500)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("third party contacted")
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
			case err.Error() == "ERR_AUTH", err.Error() == "ERR_BUSY":
			default:
				t.Error("unexpected concurrent redemption error")
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("expected one winner")
	}
	inviteCall(t, ra, "invite_forget", b.id, "")
	inviteCall(t, ra, "invite_status", b.id, "ERR_NOT_FOUND")
	inviteCall(t, ra, "invite_recover", card, "")
	inviteCall(t, ra, "invite_status", b.id, "")
	g, ok := ae.invites.(*invitations).Outbound(b.id)
	if !ok || g.InviteAddresses != i.InviteAddresses {
		t.Fatal("grant")
	}
	if _, err := rb.Call(t.Context(), "cli", "reset_token", nil); err != nil {
		t.Fatal(err)
	}
	inviteCall(t, ra, "invite_status", b.id, "ERR_AUTH")
	for _, e := range []*Engine{ae, be} {
		data, err := e.log.Export(audit.Filter{}, "jsonl")
		if err != nil || !strings.Contains(data, "invite_status") {
			t.Fatal("audit")
		}
		for _, secret := range []string{i.Secret, g.Token, ra.Token, rb.Token, e.store.Settings().Token, a.addr, b.addr, c.addr, "octact://", "PRIVATE KEY"} {
			if strings.Contains(data, secret) {
				t.Fatal("sensitive audit")
			}
		}
	}
	if ae.Stop(t.Context()) != nil {
		t.Fatal("stop")
	}
	if err := os.WriteFile(filepath.Join(a.dir, "pairings-v3.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	stdio := New(fixture{}, a.dir, "test")
	if err := stdio.ServeMCP(t.Context(), io.NopCloser(strings.NewReader("")), io.Discard); err != nil || stdio.invites != nil || stdio.server != nil || stdio.endpoint != nil || len(stdio.store.Hosts()) != 1 {
		t.Fatal("standalone stdio read QUIC grants or lost old snapshot")
	}
	if err := New(fixture{}, a.dir, "test").StartInviteQUIC(t.Context(), a.addr, b.addr, b.id); err != config.ErrInvalid {
		t.Fatal("invalid pairing state ignored")
	}
	rebindQUIC(t, a.addr)
	t.Log("single redemption, recovery, reset, legacy and stdio isolation, redaction and failed-start cleanup")
}

func rebindQUIC(t *testing.T, addr string) {
	t.Helper()
	c, err := net.ListenPacket("udp4", addr)
	if err != nil {
		t.Fatal("UDP port not released")
	}
	c.Close()
}

func TestInviteQUICMutualTLS(t *testing.T) {
	a, la := reserveQUIC(t)
	b, lb := reserveQUIC(t)
	c, lc := reserveQUIC(t)
	la.Close()
	lb.Close()
	lc.Close()
	ae, ra := a.startQUIC(t, b)
	be, rb := b.startQUIC(t, a)
	other, err := config.Open(fixture{}, c.dir)
	if err != nil {
		t.Fatal(err)
	}
	wrongCert := other.Certificate()
	other.Close()
	card := inviteCall(t, rb, "invite_issue", a.id, "")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, certs := range [][]tls.Certificate{nil, {wrongCert}} {
		cfg := pinnedTLSConfig(b.id)
		cfg.Certificates = certs
		if conn, err := ae.endpoint.dialQUIC(ctx, cfg); conn != nil || !errors.Is(err, errAuth) {
			t.Fatal("missing or wrong client pin accepted or misreported")
		}
	}
	for _, path := range []string{"/v2/status", "/v2/rpc/exec", "/v2/direct"} {
		tr := &http.Transport{DisableKeepAlives: true, DialTLSContext: func(context.Context, string, string) (net.Conn, error) {
			cfg := pinnedTLSConfig(b.id)
			cfg.Certificates = []tls.Certificate{ae.store.Certificate()}
			return ae.endpoint.dialQUIC(ctx, cfg)
		}}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+b.addr+path, nil)
		req.Header.Set("Authorization", "Bearer "+be.store.Settings().Token)
		res, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal("QUIC HTTP fixture")
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Fatal("legacy route exposed")
		}
	}
	inviteCall(t, ra, "invite_redeem", card, "")
	inviteCall(t, ra, "invite_status", b.id, "")
	if be.Stop(ctx) != nil {
		t.Fatal("stop")
	}
	c.addr = b.addr
	wrong, _ := c.startQUIC(t, a)
	inviteCall(t, ra, "invite_status", b.id, "ERR_AUTH")
	inviteCall(t, ra, "invite_recover", card, "ERR_AUTH")
	for _, action := range []string{"invite_status", "invite_recover"} {
		if events, err := wrong.log.Query(audit.Filter{Action: action}); err != nil || len(events) != 0 {
			t.Fatal("request reached wrong issuer")
		}
	}
	t.Log("wrong or absent client certificate, replaced issuer and ordinary RPC rejected")
}

func TestInviteQUICCancellation(t *testing.T) {
	a, la := reserveQUIC(t)
	b, blackhole := reserveQUIC(t)
	// Leave the UDP peer silent and observe the same numeric port on TCP.
	tcp, err := net.Listen("tcp4", b.addr)
	if err != nil {
		t.Fatal("TCP trap")
	}
	defer tcp.Close()
	la.Close()
	ae, _ := a.startQUIC(t, b)
	s := ae.invites.(*invitations)
	g := config.Grant{ID: strings.Repeat("1", 32), InviteAddresses: config.InviteAddresses{UDP: b.addr, PeerUDP: a.addr}, Token: config.Secret()}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := s.status(ctx, b.id, g); err != protocol.ErrTimeout {
		t.Fatal("deadline ignored")
	}
	read := func() {
		t.Helper()
		blackhole.SetReadDeadline(time.Now().Add(time.Second))
		_, from, err := blackhole.ReadFrom(make([]byte, 1500))
		if err != nil || from.String() != a.addr {
			t.Fatal("expected Initial from selected port")
		}
	}
	read()
	for _, shutdown := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { _, err := s.status(ctx, b.id, g); done <- err }()
		read()
		if shutdown {
			if ae.Stop(t.Context()) != nil {
				t.Fatal("stop while dialing")
			}
			rebindQUIC(t, a.addr)
		} else {
			cancel()
		}
		select {
		case err := <-done:
			if (!shutdown && err != protocol.ErrCancelled) || (shutdown && err != protocol.ErrUnreachable) {
				t.Error("unexpected cancellation result", err)
			}
		case <-time.After(time.Second):
			t.Error("dial survived cancellation")
		}
		cancel()
	}
	tcp.(*net.TCPListener).SetDeadline(time.Now().Add(30 * time.Millisecond))
	if conn, err := tcp.Accept(); err == nil {
		conn.Close()
		t.Fatal("implicit TCP fallback")
	} else if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("invalid TCP trap")
	}
	t.Log("short deadline, in-flight cancel, shutdown, port reuse and no TCP fallback")
}

func TestInviteQUICConcurrentRevoke(t *testing.T) {
	a, la := reserveQUIC(t)
	b, lb := reserveQUIC(t)
	la.Close()
	lb.Close()
	_, ra := a.startQUIC(t, b)
	h := &pausedOverview{entered: make(chan struct{}), release: make(chan struct{})}
	be := New(h, b.dir, "test")
	if err := be.StartInviteQUIC(t.Context(), b.addr, a.addr, a.id); err != nil {
		t.Fatal(err)
	}
	defer be.Stop(t.Context())
	release := sync.OnceFunc(func() { close(h.release) })
	defer release()
	rb, err := localapi.Client(h, b.dir)
	if err != nil {
		t.Fatal(err)
	}
	inviteCall(t, ra, "invite_redeem", inviteCall(t, rb, "invite_issue", a.id, ""), "")
	inviteCall(t, rb, "invite_redeem", inviteCall(t, ra, "invite_issue", b.id, ""), "")
	done := make(chan error, 1)
	go func() {
		input, _ := json.Marshal(result{"peer": b.id})
		_, err := ra.Call(t.Context(), "cli", "invite_status", input)
		done <- err
	}()
	select {
	case <-h.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("overview not started")
	}
	// B can still initiate a separate connection from the same UDP socket.
	inviteCall(t, rb, "invite_status", a.id, "")
	inviteCall(t, rb, "invite_revoke", a.id, "")
	release()
	if err := <-done; err == nil || err.Error() != "ERR_AUTH" {
		t.Fatal("status escaped concurrent revocation")
	}
	inviteCall(t, rb, "invite_status", a.id, "")
	t.Log("simultaneous incoming and outgoing status, revocation before reply, independent reverse grant")
}

func TestInviteQUICLostReceipt(t *testing.T) {
	a, la := reserveQUIC(t)
	b, lb := reserveQUIC(t)
	h := &lostReceiptHost{file: "pairings-v3.json", drop: make(chan net.Conn, 1)}
	la.Close()
	ae, ra := a.startQUIC(t, b)
	lb.Close()
	be, rb := b.startQUICWithHost(t, a, h)
	card := inviteCall(t, rb, "invite_issue", a.id, "")
	var dials atomic.Int32
	dial := ae.endpoint.dialQUIC
	ae.endpoint.dialQUIC = func(ctx context.Context, cfg *tls.Config) (net.Conn, error) {
		c, err := dial(ctx, cfg)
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
	t.Log("one redemption, QUIC closed after rename, explicit receipt lookup and status after restart")
}

func TestInviteQUICFinalCheck(t *testing.T) {
	a, la := reserveQUIC(t)
	b, lb := reserveQUIC(t)
	la.Close()
	_, ra := a.startQUIC(t, b)
	lb.Close()
	udp, err := transport.NewInviteUDP(b.addr, a.addr)
	if err != nil {
		t.Fatal(err)
	}
	q := &inviteQUIC{InviteUDP: udp}
	testFinalInviteCheck(t, a, b, ra, &inviteEndpoint{peer: a.id, path: q, dialQUIC: q.dial, dialer: &transport.PeerDialer{}})
}
