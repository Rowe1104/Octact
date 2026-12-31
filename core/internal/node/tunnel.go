package node

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

type activeTunnel struct {
	id         string
	hostAlias  string
	hostID     string
	localAddr  string
	localPort  int
	remoteAddr string
	createdAt  time.Time
	ln         net.Listener
	cancel     context.CancelFunc
	active     atomic.Int64
	mu         sync.Mutex
	conns      map[net.Conn]struct{}
	once       sync.Once
}

func (t *activeTunnel) track(c net.Conn) func() {
	t.active.Add(1)
	t.mu.Lock()
	t.conns[c] = struct{}{}
	t.mu.Unlock()
	return func() {
		t.active.Add(-1)
		t.mu.Lock()
		delete(t.conns, c)
		t.mu.Unlock()
		_ = c.Close()
	}
}

func (t *activeTunnel) close() {
	t.once.Do(func() {
		t.cancel()
		_ = t.ln.Close()
		t.mu.Lock()
		conns := make([]net.Conn, 0, len(t.conns))
		for c := range t.conns {
			conns = append(conns, c)
		}
		t.mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	})
}

func (e *Engine) handleTunnelOpen(ctx context.Context, data json.RawMessage) (any, string, error) {
	var req struct {
		Host       string `json:"host"`
		RemoteAddr string `json:"remote_addr"`
		LocalPort  int    `json:"local_port"`
	}
	if err := decodeStrict(data, &req); err != nil || req.RemoteAddr == "" || req.LocalPort < 0 || req.LocalPort > 65535 {
		return nil, "", protocol.ErrParams
	}
	if !config.ValidAddress(req.RemoteAddr, false) {
		return nil, "", protocol.ErrParams
	}
	h, isLocal, err := e.resolveHost(req.Host)
	if err != nil {
		return nil, "", err
	}
	e.mu.Lock()
	if e.closing {
		e.mu.Unlock()
		return nil, "", protocol.ErrUnavailable
	}
	e.mu.Unlock()
	// Always bind strictly to local loopback 127.0.0.1.
	ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(req.LocalPort))
	if err != nil {
		return nil, "", protocol.Code("ERR_TUNNEL_BIND")
	}
	bound := ln.Addr().(*net.TCPAddr)
	tctx, tcancel := context.WithCancel(e.ctx)
	id := "tun_" + rand.Text()
	alias := "local"
	hostID := ""
	if !isLocal {
		alias = h.Alias
		hostID = h.NodeID
	}
	t := &activeTunnel{
		id:         id,
		hostAlias:  alias,
		hostID:     hostID,
		localAddr:  bound.String(),
		localPort:  bound.Port,
		remoteAddr: req.RemoteAddr,
		createdAt:  time.Now().UTC(),
		ln:         ln,
		cancel:     tcancel,
		conns:      make(map[net.Conn]struct{}),
	}
	e.mu.Lock()
	if e.closing {
		e.mu.Unlock()
		tcancel()
		_ = ln.Close()
		return nil, "", protocol.ErrUnavailable
	}
	e.tunnels[id] = t
	e.mu.Unlock()

	go func() {
		for {
			localConn, err := ln.Accept()
			if err != nil {
				return
			}
			go e.serveTunnelConn(tctx, t, h, isLocal, localConn)
		}
	}()

	return result{
		"tunnel_id":   id,
		"host":        alias,
		"local_addr":  bound.String(),
		"local_port":  bound.Port,
		"remote_addr": req.RemoteAddr,
	}, hostID, nil
}

func (e *Engine) serveTunnelConn(ctx context.Context, t *activeTunnel, h config.Host, isLocal bool, localConn net.Conn) {
	if !e.enter() {
		_ = localConn.Close()
		return
	}
	defer e.leave()
	releaseLocal := t.track(localConn)
	defer releaseLocal()

	var remoteConn net.Conn
	var reader io.Reader
	var err error
	if isLocal {
		dialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		var d net.Dialer
		remoteConn, err = d.DialContext(dialCtx, "tcp", t.remoteAddr)
		cancel()
		if err != nil {
			return
		}
		reader = remoteConn
	} else {
		remoteConn, reader, err = e.dialRemoteTunnel(ctx, h, t.remoteAddr)
		if err != nil {
			return
		}
	}
	releaseRemote := t.track(remoteConn)
	defer releaseRemote()

	if transferred, err := pumpBidirectional(localConn, remoteConn, reader); err == nil && transferred && !isLocal {
		e.succeeded(h.NodeID, "tunnel_session", nil)
	}
}

func (e *Engine) dialRemoteTunnel(ctx context.Context, h config.Host, remoteAddr string) (net.Conn, io.Reader, error) {
	dialCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	conn, _, err := e.dialPeerTLS(dialCtx, h)
	if err != nil {
		return nil, nil, err
	}
	cfg := e.store.Settings()
	reqLine := fmt.Sprintf("POST /v2/stream/tunnel?addr=%s HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nX-Octact-Peer: %s\r\nX-Octact-Peer-Name: %s\r\nConnection: Upgrade\r\nUpgrade: octact-tunnel\r\nContent-Length: 0\r\n\r\n",
		url.QueryEscape(remoteAddr), h.LANAddr, h.Token, cfg.NodeID, cfg.Name)
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	if _, err := io.WriteString(conn, reqLine); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, &http.Request{Method: "POST"})
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	if res.StatusCode != http.StatusSwitchingProtocols {
		res.Body.Close()
		_ = conn.Close()
		return nil, nil, protocol.Code("ERR_TUNNEL_DIAL")
	}
	return conn, br, nil
}

// Hijacked sockets no longer receive StateClosed. Keep both ends for reset
// and shutdown, but only the authenticated peer contributes a session.
func (e *Engine) trackTunnel(peer, target net.Conn) func() {
	t := &e.inbound
	t.mu.Lock()
	defer t.mu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	p := t.conns[sessionKey(peer)]
	if e.closing || p == nil {
		return nil
	}
	e.hijacked[peer] = target
	p.ActiveTunnels++
	t.changed()
	return func() {
		e.mu.Lock()
		delete(e.hijacked, peer)
		e.mu.Unlock()
		t.mu.Lock()
		p.ActiveTunnels--
		p.LastActiveAt = time.Now().UTC()
		p.idleSince = p.LastActiveAt
		t.changed()
		t.mu.Unlock()
		t.closed(peer)
	}
}

func (e *Engine) handleStreamTunnel(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	source := e.peerSource(r)
	code := ""
	defer func() {
		e.log.Record(audit.DirectionInbound, source, "local", "tunnel_open", time.Since(start), code)
	}()
	addr := r.URL.Query().Get("addr")
	if !config.ValidAddress(addr, false) {
		code = "ERR_INVALID_PARAMS"
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	dialCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	var d net.Dialer
	targetConn, err := d.DialContext(dialCtx, "tcp", addr)
	cancel()
	if err != nil {
		code = "ERR_TUNNEL_DIAL"
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = targetConn.Close()
		code = "ERR_INTERNAL"
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	peerConn, rw, err := hj.Hijack()
	if err != nil {
		_ = targetConn.Close()
		code = "ERR_IO"
		return
	}
	defer peerConn.Close()
	defer targetConn.Close()
	release := e.trackTunnel(peerConn, targetConn)
	if release == nil {
		code = "ERR_CANCELLED"
		return
	}
	defer release()

	_ = peerConn.SetDeadline(time.Time{})
	if _, err := rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: octact-tunnel\r\n\r\n"); err != nil {
		code = "ERR_IO"
		return
	}
	if err := rw.Flush(); err != nil {
		code = "ERR_IO"
		return
	}
	if transferred, err := pumpBidirectional(targetConn, peerConn, rw.Reader); err != nil {
		code = "ERR_IO"
	} else if transferred {
		e.incomingSuccess(r, "tunnel_session", nil)
	}
}

func pumpBidirectional(a, b net.Conn, bReader io.Reader) (bool, error) {
	type result struct {
		n   int64
		err error
	}
	finished := make(chan result, 2)
	pump := func(dst net.Conn, src io.Reader) {
		n, err := io.Copy(dst, src)
		if err == nil {
			if cw, ok := dst.(interface{ CloseWrite() error }); ok {
				err = cw.CloseWrite()
			} else {
				err = dst.SetReadDeadline(time.Now())
			}
		}
		finished <- result{n, err}
	}
	go pump(b, a)
	go pump(a, bReader)
	first := <-finished
	if first.err != nil {
		// A clean TLS close would convert an interrupted transfer into EOF
		// at the other node. Abort both directions and unblock the second copy.
		for _, c := range []net.Conn{a, b} {
			if wrapped, ok := c.(interface{ NetConn() net.Conn }); ok {
				c = wrapped.NetConn()
			}
			if tcp, ok := c.(*net.TCPConn); ok {
				_ = tcp.SetLinger(0)
			}
			_ = c.Close()
		}
	}
	last := <-finished
	if first.err != nil {
		return false, first.err
	}
	if last.err != nil {
		return false, last.err
	}
	return first.n+last.n > 0, nil
}

func (e *Engine) handleTunnelList() any {
	e.mu.Lock()
	list := make([]result, 0, len(e.tunnels))
	for _, t := range e.tunnels {
		list = append(list, result{
			"tunnel_id":    t.id,
			"host":         t.hostAlias,
			"local_addr":   t.localAddr,
			"local_port":   t.localPort,
			"remote_addr":  t.remoteAddr,
			"active_conns": t.active.Load(),
			"created_at":   t.createdAt.Format(time.RFC3339),
		})
	}
	e.mu.Unlock()
	return result{"tunnels": list}
}

func (e *Engine) handleTunnelClose(data json.RawMessage) (any, error) {
	var req struct {
		TunnelID string `json:"tunnel_id"`
	}
	if err := decodeStrict(data, &req); err != nil || req.TunnelID == "" {
		return nil, protocol.ErrParams
	}
	e.mu.Lock()
	t, ok := e.tunnels[req.TunnelID]
	if ok {
		delete(e.tunnels, req.TunnelID)
	}
	e.mu.Unlock()
	if !ok {
		return nil, protocol.ErrNotFound
	}
	t.close()
	return result{"ok": true}, nil
}
