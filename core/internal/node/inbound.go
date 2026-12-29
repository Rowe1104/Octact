package node

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/transport"
)

const peerNameHeader = "X-Octact-Peer-Name"
const inboundGrace = 45 * time.Second

func setPeerHeaders(r *http.Request, cfg config.Settings) {
	r.Header.Set("X-Octact-Peer", cfg.NodeID)
	r.Header.Set(peerNameHeader, cfg.Name)
}

// InboundPeer contains only display metadata. A name is never proof of identity.
type InboundPeer struct {
	PeerID          string    `json:"peer_id"`
	Alias           string    `json:"alias"`
	Transport       string    `json:"transport"`
	RemoteAddr      string    `json:"remote_addr"`
	ConnectedAt     time.Time `json:"connected_at"`
	LastActiveAt    time.Time `json:"last_active_at"`
	LastAction      string    `json:"last_action"`
	ActiveConns     int       `json:"active_conns"`
	ActiveTunnels   int       `json:"active_tunnels"`
	ActiveTransfers int       `json:"active_transfers"`
	idleSince       time.Time // A socket close starts grace but is not peer activity.
}

type InboundStatus struct {
	Peers          []InboundPeer `json:"inbound_peers"`
	ActiveSessions int           `json:"active_sessions"`
}

// TCP and QUIC share this key. Each directStream belongs to a single QUIC session.
type inboundConn interface{ RemoteAddr() net.Addr }

type inboundTracker struct {
	mu        sync.Mutex
	peers     map[string]*InboundPeer
	conns     map[inboundConn]*InboundPeer
	listeners map[chan struct{}]struct{}
}

func (t *inboundTracker) changed() {
	for ch := range t.listeners {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func inboundAction(path string) string {
	switch path {
	case "/v2/status":
		return "host_status"
	case "/v2/direct":
		return "direct"
	case "/v2/stream/tunnel":
		return "tunnel_open"
	case "/v2/stream/fs":
		return "fs_transfer"
	}
	if strings.HasPrefix(path, blockPath) {
		return "fs_transfer"
	}
	if action, ok := strings.CutPrefix(path, "/v2/rpc/"); ok && isRemoteCallable(action) {
		return action
	}
	return "unknown"
}

func sessionKey(conn net.Conn) inboundConn {
	if s, ok := conn.(*directStream); ok {
		return s.session
	}
	return conn
}

func (p *InboundPeer) expired(now time.Time) bool {
	return p.ActiveConns == 0 && p.ActiveTunnels == 0 && p.ActiveTransfers == 0 && now.Sub(p.idleSince) >= inboundGrace
}

// Called under mu, serializing authorization and registration with token rotation.
func (t *inboundTracker) record(r *http.Request, conn net.Conn) {
	key := sessionKey(conn)
	ip, _ := netip.ParseAddrPort(r.RemoteAddr)
	addr := ip.Addr().Unmap().WithZone("")
	id := r.Header.Get("X-Octact-Peer")
	if r.TLS != nil && len(r.TLS.PeerCertificates) == 1 {
		id = config.NodeID(r.TLS.PeerCertificates[0].Raw)
	} else if !config.ValidFingerprint(id) {
		id = "unknown-" + addr.String()
	}
	now := time.Now().UTC()
	if t.peers == nil {
		t.peers = make(map[string]*InboundPeer)
		t.conns = make(map[inboundConn]*InboundPeer)
	}
	p := t.peers[id]
	if p == nil || p.expired(now) {
		p = &InboundPeer{PeerID: id, ConnectedAt: now}
		t.peers[id] = p
	}
	p.Alias = ""
	if name := strings.TrimSpace(r.Header.Get(peerNameHeader)); config.Label(name) && !config.ValidSecret(name) {
		p.Alias = name
	}
	p.RemoteAddr = addr.String()
	p.Transport = "lan"
	stream, quic := conn.(*directStream)
	if quic {
		p.Transport = "quic"
	} else if tcp, ok := conn.(*tls.Conn); ok && transport.IsMesh(tcp.NetConn()) {
		p.Transport = "easytier"
	}
	p.LastActiveAt = now
	p.idleSince = now
	p.LastAction = inboundAction(r.URL.Path)
	if old := t.conns[key]; key != nil && old != p {
		if old != nil {
			old.ActiveConns--
			old.idleSince = now
		}
		p.ActiveConns++
		t.conns[key] = p
		if quic {
			context.AfterFunc(stream.session.Context(), func() { t.closed(key) })
		}
	}
	t.changed()
}

func (t *inboundTracker) closed(key inboundConn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if p := t.conns[key]; p != nil {
		delete(t.conns, key)
		p.ActiveConns--
		p.idleSince = time.Now().UTC()
		t.changed()
	}
}

// Keep a logical transfer alive across parallel blocks, including idle intervals.
// Capturing the record pointer prevents a late completion affecting a new login.
func (t *inboundTracker) startTransfer(r *http.Request) func() {
	conn, _ := r.Context().Value(peerConnKey{}).(net.Conn)
	t.mu.Lock()
	defer t.mu.Unlock()
	p := t.conns[sessionKey(conn)]
	if p == nil {
		return func() {}
	}
	p.ActiveTransfers++
	t.changed()
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		p.ActiveTransfers--
		p.LastActiveAt = time.Now().UTC()
		p.idleSince = p.LastActiveAt
		t.changed()
	}
}

func (t *inboundTracker) reap(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, p := range t.peers {
		if p.expired(now) {
			delete(t.peers, id)
			t.changed()
		}
	}
}

func (t *inboundTracker) run(ctx context.Context) {
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case now := <-tick.C:
			t.reap(now)
		case <-ctx.Done():
			return
		}
	}
}

func (e *Engine) InboundStatus() InboundStatus {
	t := &e.inbound
	t.mu.Lock()
	s := InboundStatus{Peers: make([]InboundPeer, 0, len(t.peers)), ActiveSessions: len(t.conns)}
	for _, p := range t.peers {
		s.Peers = append(s.Peers, *p)
	}
	t.mu.Unlock()
	for i := range s.Peers {
		p := &s.Peers[i]
		if h, ok := e.store.Find(p.PeerID); ok && h.NodeID == p.PeerID {
			p.Alias = h.Alias
		}
		if p.Transport == "easytier" && e.mesh != nil {
			p.Transport = e.mesh.InboundPath(e.ctx, p.RemoteAddr)
		}
	}
	sort.Slice(s.Peers, func(i, j int) bool {
		a, b := s.Peers[i], s.Peers[j]
		if a.ConnectedAt.Equal(b.ConnectedAt) {
			return a.PeerID < b.PeerID
		}
		return a.ConnectedAt.Before(b.ConnectedAt)
	})
	return s
}

// WatchInbound delivers an initial snapshot and coalesces changes at 500 ms.
// Run in a dedicated goroutine. Callbacks run without engine locks.
func (e *Engine) WatchInbound(ctx context.Context, notify func(InboundStatus)) {
	t := &e.inbound
	changes := make(chan struct{}, 1)
	t.mu.Lock()
	if t.listeners == nil {
		t.listeners = make(map[chan struct{}]struct{})
	}
	t.listeners[changes] = struct{}{}
	t.mu.Unlock()
	defer func() { t.mu.Lock(); delete(t.listeners, changes); t.mu.Unlock() }()
	for {
		state := e.InboundStatus()
		if ctx.Err() != nil || e.ctx.Err() != nil {
			return
		}
		notify(state)
		select {
		case <-ctx.Done():
			return
		case <-e.ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
		select {
		case <-ctx.Done():
			return
		case <-e.ctx.Done():
			return
		case <-changes:
		}
	}
}
