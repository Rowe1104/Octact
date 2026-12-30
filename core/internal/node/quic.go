package node

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/quic-go/quic-go"

	"octact/core/internal/config"
	"octact/core/internal/statusdiag"
	"octact/core/internal/transport"
)

const directProtocol = "octact/direct-1"
const featureHeader = "X-Octact-Features"

type offer struct {
	Caller, Target    string
	Candidates        []netip.AddrPort
	LAN, Wide, Duplex bool
}

type answer struct {
	Key        []byte
	Candidates []netip.AddrPort
}

// Bind the ephemeral check to both pinned identities, including one-way
// pairings where the recipient has not saved the initiator as a host.
func checkKey(q offer, a answer) []byte {
	if len(a.Key) != 32 {
		return nil
	}
	h := hmac.New(sha256.New, a.Key)
	h.Write([]byte(directProtocol))
	h.Write([]byte(q.Caller))
	h.Write([]byte(q.Target))
	return h.Sum(nil)
}

func directTLS(cert tls.Certificate, id string) *tls.Config {
	cfg := pinnedTLSConfig(id)
	cfg.NextProtos = []string{directProtocol}
	cfg.Certificates = []tls.Certificate{cert}
	cfg.ClientAuth = tls.RequireAnyClientCert
	return cfg
}

func directConfig() *quic.Config {
	return &quic.Config{HandshakeIdleTimeout: 4 * time.Second, MaxIdleTimeout: 60 * time.Second, MaxIncomingStreams: 32, MaxIncomingUniStreams: -1, Allow0RTT: false}
}

// HTTP/1 framing is local to a bidirectional QUIC stream. The stream already
// has mutual TLS, so it must never pass through the TCP TLS listener.
type directStream struct {
	*quic.Stream
	session   *quic.Conn
	peer      string
	closeOnce sync.Once
	release   func()
}

func (s *directStream) LocalAddr() net.Addr { return s.session.LocalAddr() }

func (s *directStream) RemoteAddr() net.Addr { return s.session.RemoteAddr() }

func (s *directStream) Close() error {
	s.closeOnce.Do(func() {
		s.CancelRead(0)
		_ = s.Stream.Close()
		if s.release != nil {
			s.release()
		}
	})
	return nil
}

type directSession struct {
	conn *quic.Conn

	mu       sync.Mutex
	active   int
	draining bool
	duplex   bool
}

func (d *directSession) release() {
	d.mu.Lock()
	d.active--
	closeNow := d.draining && d.active == 0
	d.mu.Unlock()
	if closeNow && !d.duplex {
		d.conn.CloseWithError(0, "retired")
	}
}

func (d *directSession) retire() {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.draining = true
	idle := d.active == 0
	d.mu.Unlock()
	if idle && !d.duplex {
		d.conn.CloseWithError(0, "retired")
	}
}

func (d *directSession) open(ctx context.Context) (net.Conn, error) {
	d.mu.Lock()
	if d.draining {
		d.mu.Unlock()
		return nil, net.ErrClosed
	}
	d.active++
	d.mu.Unlock()
	stream, err := d.conn.OpenStreamSync(ctx)
	if err != nil {
		d.release()
		return nil, err
	}
	return &directStream{Stream: stream, session: d.conn, release: d.release}, nil
}

func addrIP(a net.Addr) netip.Addr {
	if a == nil {
		return netip.Addr{}
	}
	p, _ := netip.ParseAddrPort(a.String())
	return p.Addr().Unmap()
}

func (e *Engine) handleDirect(w http.ResponseWriter, r *http.Request) {
	var q offer
	local := e.store.Settings()
	if e.direct == nil || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&q) != nil || q.Caller != r.Header.Get("X-Octact-Peer") || !config.ValidFingerprint(q.Caller) || q.Target != local.NodeID || len(q.Candidates) == 0 || len(q.Candidates) > 10 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	select {
	case e.directSlots <- struct{}{}:
	default:
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	var src, dst netip.Addr
	if q.LAN {
		if a, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok {
			src = addrIP(a)
			remote, _ := netip.ParseAddrPort(r.RemoteAddr)
			dst = remote.Addr().Unmap()
		}
	}
	gen := e.generation.Load()
	set := transport.Gather(r.Context(), e.networkPort(), src, q.Wide && local.EasyTierEnabled)
	a := answer{Key: make([]byte, 32), Candidates: set.Addresses()}
	rand.Read(a.Key)
	if len(a.Candidates) == 0 || r.Context().Err() != nil || gen != e.generation.Load() {
		set.Close()
		<-e.directSlots
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if json.NewEncoder(w).Encode(a) != nil {
		set.Close()
		<-e.directSlots
		return
	}
	e.serveCandidate(set, q, a, dst, gen)
}

func (e *Engine) serveCandidate(set *transport.CandidateSet, q offer, a answer, dst netip.Addr, gen uint64) {
	cfg := directTLS(e.store.Certificate(), q.Caller)
	go func() {
		defer func() { <-e.directSlots }()
		win, err := set.Check(e.ctx, q.Candidates, dst, checkKey(q, a), false)
		if err != nil {
			if !q.LAN && !q.Wide && gen == e.generation.Load() && e.ctx.Err() == nil {
				e.retryInbound(q.Caller)
			}
			return
		}
		defer win.Conn.Close()
		if gen != e.generation.Load() {
			return
		}
		listener, err := quic.Listen(win.Conn, cfg, directConfig())
		if err != nil {
			return
		}
		defer listener.Close()
		ctx, cancel := context.WithTimeout(e.ctx, 5*time.Second)
		conn, err := listener.Accept(ctx)
		cancel()
		if err != nil {
			return
		}
		defer conn.CloseWithError(0, "closed")
		if q.Duplex {
			// Reverse use is possible only for a host that has already been
			// paired and contacted locally. Never learn credentials from an offer.
			e.mu.Lock()
			pc := e.cache[q.Caller]
			e.mu.Unlock()
			if h, ok := e.store.Find(q.Caller); ok && pc != nil && pc.host == h && h.NodeID == q.Caller {
				go func() {
					probe, stop := context.WithTimeout(pc.dialCtx, 5*time.Second)
					defer stop()
					pc.promote(probe, &directSession{conn: conn, duplex: true}, true)
				}()
			}
		}
		e.acceptDirect(conn, q.Caller)
	}()
}

func (e *Engine) acceptDirect(conn *quic.Conn, id string) {
	for {
		stream, err := conn.AcceptStream(e.ctx)
		if err != nil {
			return
		}
		e.direct.Push(&directStream{Stream: stream, session: conn, peer: id})
	}
}

// A successful check on the outbound half does not grant reverse
// authority. Independently verify the saved token and identity in each direction.
func (pc *peerClient) promote(ctx context.Context, d *directSession, inbound bool) bool {
	pc.mu.Lock()
	busy := pc.session != nil && pc.session.conn.Context().Err() == nil
	pc.mu.Unlock()
	if inbound && busy {
		return false
	}
	ctx, t := statusdiag.Begin(ctx, "verify")
	defer t.Mark("verify_done")
	tr := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16384, DialTLSContext: func(c context.Context, _, _ string) (net.Conn, error) { return d.open(c) }}
	ping, err := http.NewRequestWithContext(ctx, "GET", "https://"+pc.host.LANAddr+"/v2/status", nil)
	if err != nil {
		return false
	}
	ping.Header.Set("Authorization", "Bearer "+pc.host.Token)
	setPeerHeaders(ping, pc.engine.store.Settings())
	start := time.Now()
	if t != nil {
		ping = traceRequest(ping, t)
	}
	reply, err := tr.RoundTrip(ping)
	t.Result("headers", err)
	if err != nil {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(reply.Body, 16384))
	reply.Body.Close()
	var status peerStatus
	if err != nil || reply.StatusCode != 200 || json.Unmarshal(data, &status) != nil || status.NodeID != pc.host.NodeID {
		return false
	}
	pc.mu.Lock()
	if ctx.Err() != nil || inbound && (pc.session != nil && pc.session.conn.Context().Err() == nil) {
		pc.mu.Unlock()
		return false
	}
	old := pc.session
	pc.session = d
	pc.retryDirect = time.Time{}
	pc.blocks.Store(reply.Header.Get(featureHeader) == "direct-1 blocks-1")
	pc.delta.Store(reply.Header.Get(syncHeader) == "1")
	for i := range pc.paths {
		pc.paths[i].connect.retry = time.Time{}
		pc.paths[i].connect.failures = 0
		for j := range pc.paths[i].usage {
			pc.paths[i].usage[j].retry = time.Time{}
		}
	}
	pc.paths[direct] = pathState{}
	elapsed := time.Since(start)
	pc.paths[direct].connect.success(elapsed)
	pc.budget.promoted(elapsed, old != nil)
	pc.mu.Unlock()
	old.retire()
	return true
}

func (pc *peerClient) tryDirect(p peerPath, local, remote netip.Addr) {
	pc.upgrade(p, local, remote, nil)
}

// One bounded upgrade sequence per identity and network generation. Only
// disposable socket negotiations are retried, never an application request.
func (pc *peerClient) upgrade(p peerPath, local, remote netip.Addr, fast *inlineOffer) {
	e := pc.engine
	if p == direct || e.ctx == nil || pc.dialCtx == nil {
		if fast != nil {
			fast.set.Close()
		}
		return
	}
	pc.mu.Lock()
	if pc.connecting || time.Now().Before(pc.retryDirect) || pc.session != nil && pc.session.conn.Context().Err() == nil {
		pc.mu.Unlock()
		if fast != nil {
			fast.set.Close()
		}
		return
	}
	pc.connecting = true
	pc.upgrading = make(chan struct{})
	pc.mu.Unlock()
	go func() {
		defer func() {
			pc.mu.Lock()
			pc.connecting = false
			close(pc.upgrading)
			pc.upgrading = nil
			if pc.session == nil || pc.session.conn.Context().Err() != nil {
				pc.retryDirect = time.Now().Add(5 * time.Second)
			}
			pc.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(pc.dialCtx, 25*time.Second)
		ctx, t := statusdiag.Begin(ctx, "upgrade")
		defer t.Mark("upgrade_done")
		defer cancel()
		stop := context.AfterFunc(e.ctx, cancel)
		defer stop()
		if fast != nil {
			ok := pc.connectChecked(ctx, fast.set, fast.q, fast.a, netip.Addr{})
			fast.set.Close()
			if ok {
				return
			}
		}
		for _, delay := range []time.Duration{0, 500 * time.Millisecond, 1500 * time.Millisecond} {
			if delay > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
			}
			pc.mu.Lock()
			ready := pc.session != nil && pc.session.conn.Context().Err() == nil
			pc.mu.Unlock()
			if ready || ctx.Err() != nil {
				return
			}
			trial, end := context.WithTimeout(ctx, 8*time.Second)
			done := pc.exchange(trial, p, local, remote)
			end()
			if done {
				return
			}
		}
	}()
}

func (pc *peerClient) exchange(ctx context.Context, p peerPath, local, remote netip.Addr) bool {
	e := pc.engine
	if p != lan {
		local = netip.Addr{}
		remote = netip.Addr{}
	}
	cfg := e.store.Settings()
	wide := cfg.EasyTierEnabled && pc.host.MeshName != "" && p == mesh
	set := transport.Gather(ctx, e.networkPort(), local, wide)
	defer set.Close()
	if len(set.Addresses()) == 0 {
		return false
	}
	q := offer{Caller: cfg.NodeID, Target: pc.host.NodeID, Candidates: set.Addresses(), LAN: p == lan, Wide: wide, Duplex: e.direct != nil}
	body, _ := json.Marshal(q)
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+pc.host.LANAddr+"/v2/direct", bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+pc.host.Token)
	setPeerHeaders(req, cfg)
	res, _, err := pc.send(req, p)
	if err != nil {
		return errors.Is(err, errAuth)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 4097))
	res.Body.Close()
	if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusBadRequest {
		return true
	}
	var a answer
	if err != nil || res.StatusCode != 200 || len(data) > 4096 || json.Unmarshal(data, &a) != nil {
		return false
	}
	return pc.connectChecked(ctx, set, q, a, remote)
}
func (pc *peerClient) connectChecked(ctx context.Context, set *transport.CandidateSet, q offer, a answer, remote netip.Addr) bool {
	e := pc.engine
	win, err := set.Check(ctx, a.Candidates, remote, checkKey(q, a), true)
	if err != nil {
		return false
	}
	conn, err := quic.Dial(ctx, win.Conn, net.UDPAddrFromAddrPort(win.Peer), directTLS(e.store.Certificate(), pc.host.NodeID), directConfig())
	if err != nil {
		win.Conn.Close()
		return false
	}
	d := &directSession{conn: conn, duplex: q.Duplex}
	context.AfterFunc(conn.Context(), func() { win.Conn.Close() })
	cut := context.AfterFunc(e.ctx, func() { conn.CloseWithError(0, "shutdown") })
	context.AfterFunc(conn.Context(), func() { cut() })
	if q.Duplex {
		go e.acceptDirect(conn, pc.host.NodeID)
	}
	if !pc.promote(ctx, d, false) {
		conn.CloseWithError(0, "unverified")
	}
	return true
}
