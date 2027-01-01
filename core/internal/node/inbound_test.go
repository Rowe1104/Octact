package node

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/internal/config"
)

func waitInbound(t *testing.T, e *Engine, ready func(InboundStatus) bool) InboundStatus {
	t.Helper()
	for limit := time.Now().Add(5 * time.Second); ; {
		s := e.InboundStatus()
		if ready(s) {
			return s
		}
		if time.Now().After(limit) {
			t.Fatalf("unexpected peers %d sessions %d", len(s.Peers), s.ActiveSessions)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestInboundAuthorizationAndNames(t *testing.T) {
	e, _, _ := launch(t)
	a, _, _ := launch(t)
	cfg := a.store.Settings()
	cfg.Name = "控制端 ✨"
	req := httptest.NewRequest("GET", "/v2/status", nil)
	setPeerHeaders(req, cfg)
	w := httptest.NewRecorder()
	e.handlePeer(w, req)
	if w.Code != 401 || len(e.InboundStatus().Peers) != 0 {
		t.Fatal("unauthorized connection counted")
	}
	req.Header.Set("Authorization", "Bearer "+e.store.Settings().Token)
	check := func(name string) {
		t.Helper()
		e.handlePeer(httptest.NewRecorder(), req)
		peers := e.settingsPayload()["inbound_peers"].([]InboundPeer)
		if len(peers) != 1 || peers[0].Alias != name || peers[0].PeerID != cfg.NodeID || peers[0].LastAction != "host_status" {
			t.Fatal("wrong identity or status")
		}
	}
	check(cfg.Name)
	req.Header.Del(peerNameHeader)
	check("")
	req.Header.Set(peerNameHeader, "bad/name")
	check("")
	req.Header.Set(peerNameHeader, config.Secret())
	check("")
	setPeerHeaders(req, cfg)
	if _, err := e.store.AddCode(a.store.Settings().Code(a.addr), "本机别名"); err != nil {
		t.Fatal(err)
	}
	check("本机别名")
	if inboundAction("/v2/rpc/private-data") != "unknown" || inboundAction("/v2/rpc/exec") != "exec" {
		t.Fatal("action allowlist")
	}
}

func TestInboundParallelPeersAndGrace(t *testing.T) {
	e, _, _ := launch(t)
	cfg := e.store.Settings()
	var group sync.WaitGroup
	clients := make([]*http.Transport, 3)
	for i := range clients {
		tr := &http.Transport{TLSClientConfig: pinnedTLSConfig(cfg.NodeID)}
		clients[i] = tr
		defer tr.CloseIdleConnections()
		group.Go(func() {
			for range 2 {
				r, err := http.NewRequestWithContext(t.Context(), "GET", "https://"+e.addr+"/v2/status", nil)
				if err != nil {
					t.Error(err)
					return
				}
				r.Header.Set("Authorization", "Bearer "+cfg.Token)
				r.Header.Set("X-Octact-Peer", strings.Repeat([]string{"a", "a", "b"}[i], 64))
				res, err := tr.RoundTrip(r)
				if err != nil {
					t.Error(err)
					return
				}
				_, err = io.Copy(io.Discard, res.Body)
				res.Body.Close()
				if err != nil || res.StatusCode != 200 {
					t.Error("status failed")
				}
			}
		})
	}
	group.Wait()
	s := e.InboundStatus()
	if len(s.Peers) != 2 || s.ActiveSessions != 3 || e.ActiveSessions() != 3 {
		t.Fatal("one session per connection")
	}
	for _, p := range s.Peers {
		if p.Transport != "lan" || p.RemoteAddr != "127.0.0.1" || p.ActiveConns != map[byte]int{'a': 2, 'b': 1}[p.PeerID[0]] {
			t.Fatal("bad LAN peer")
		}
	}
	e.inbound.reap(time.Now().Add(time.Hour))
	for _, tr := range clients {
		tr.CloseIdleConnections()
	}
	s = waitInbound(t, e, func(s InboundStatus) bool { return s.ActiveSessions == 0 })
	if len(s.Peers) != 2 {
		t.Fatal("peer disappeared too early")
	}
	for _, p := range s.Peers {
		if p.expired(p.idleSince.Add(45*time.Second-time.Nanosecond)) || !p.expired(p.idleSince.Add(45*time.Second)) {
			t.Fatal("grace boundary")
		}
	}
	e.inbound.reap(time.Now().Add(45 * time.Second))
	if peers := e.InboundStatus().Peers; peers == nil || len(peers) != 0 {
		t.Fatal("expected empty array")
	}
}

func TestInboundTunnelAndReset(t *testing.T) {
	a, _, _ := launch(t)
	b, rt, _ := launch(t)
	h, err := a.store.AddCode(b.store.Settings().Code(b.addr), "target")
	if err != nil {
		t.Fatal(err)
	}
	h, _ = a.store.Find(h.NodeID)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, _, err := a.dialRemoteTunnel(t.Context(), h, ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	other, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	s := b.InboundStatus()
	if len(s.Peers) != 1 || s.ActiveSessions != 1 || s.Peers[0].ActiveTunnels != 1 || s.Peers[0].ActiveConns != 1 || s.Peers[0].Alias != a.store.Settings().Name {
		t.Fatal("tunnel counted incorrectly")
	}
	callJSON(t, rt, "reset_token", map[string]any{})
	if b.ActiveSessions() != 0 || len(b.InboundStatus().Peers) != 0 {
		t.Fatal("stale peers after reset")
	}
	for _, end := range []net.Conn{other, c} {
		_ = end.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, err = end.Read(make([]byte, 1))
		if timeout, ok := err.(net.Error); err == nil || ok && timeout.Timeout() {
			t.Fatal("tunnel endpoint still open")
		}
	}
}

func TestInboundQUICSession(t *testing.T) {
	if NativeOnly {
		t.Skip("legacy QUIC upgrade is excluded from octact_native")
	}
	a, b, h := syncPair(t)
	pc := a.getPeerClient(h)
	loop := netip.MustParseAddr("127.0.0.1")
	pc.tryDirect(lan, loop, loop)
	waitInbound(t, b, func(s InboundStatus) bool {
		pc.mu.Lock()
		defer pc.mu.Unlock()
		return pc.session != nil && len(s.Peers) == 1 && s.Peers[0].Transport == "quic"
	})
	for range 3 {
		if _, path, err := a.remoteStatus(t.Context(), h); err != nil || path != "quic" {
			t.Fatal("missing QUIC status")
		}
	}
	pc.mu.Lock()
	session := pc.session.conn
	pc.mu.Unlock()
	pc.closeIdle()
	waitInbound(t, b, func(s InboundStatus) bool { return s.ActiveSessions == 1 && s.Peers[0].ActiveConns == 1 })
	session.CloseWithError(0, "done")
	waitInbound(t, b, func(s InboundStatus) bool { return s.ActiveSessions == 0 && s.Peers[0].ActiveConns == 0 })
}

func TestInboundWatchAndTransfer(t *testing.T) {
	// Isolate the throttle from disk latency and audit writes.
	server, _, _ := launch(t)
	synctest.Test(t, func(t *testing.T) {
		e := New(fixture{}, "", "test")
		e.ctx = t.Context()
		e.store = server.store
		ctx, cancel := context.WithCancel(e.ctx)
		defer cancel()
		// synctest.Wait accounts for past work, not future callbacks.
		// Hand off one snapshot per tick and fail on duplicate notifications.
		events := make(chan InboundStatus, 1)
		go func() {
			defer close(events)
			e.WatchInbound(ctx, func(s InboundStatus) {
				select {
				case events <- s:
				default:
					t.Error("unexpected extra notification")
				}
			})
		}()
		next := func() InboundStatus {
			t.Helper()
			synctest.Wait()
			if len(events) != 1 {
				t.Fatal("missing notification")
			}
			return <-events
		}
		if len(next().Peers) != 0 {
			t.Fatal("missing initial status")
		}
		c, other := net.Pipe()
		defer c.Close()
		defer other.Close()
		req := httptest.NewRequest("GET", "/v2/stream/fs", nil).WithContext(peerConnContext(ctx, c))
		e.inbound.mu.Lock()
		for range 5 {
			e.inbound.record(req, c)
		}
		e.inbound.mu.Unlock()
		finish := e.inbound.startTransfer(req)
		e.track(c, http.StateClosed)
		e.inbound.reap(time.Now().Add(time.Hour))
		time.Sleep(499 * time.Millisecond)
		synctest.Wait()
		if len(events) != 0 {
			t.Fatal("early notification")
		}
		time.Sleep(time.Millisecond)
		active := next()
		if len(active.Peers) != 1 || active.Peers[0].ActiveTransfers != 1 || active.ActiveSessions != 0 {
			t.Fatal("changes not coalesced")
		}
		finish()
		current := e.InboundStatus()
		if len(current.Peers) != 1 || current.Peers[0].ActiveTransfers != 0 || active.Peers[0].ActiveTransfers != 1 {
			t.Fatal("transfer completion must not mutate the earlier snapshot")
		}
		if err := e.resetToken(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
		if len(next().Peers) != 0 {
			t.Fatal("reset notification")
		}
		cancel()
		// Closing events happens after WatchInbound unregisters its listener.
		if _, open := <-events; open || len(e.inbound.listeners) != 0 {
			t.Fatal("watch did not stop")
		}
	})
}
