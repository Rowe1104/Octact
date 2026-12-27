package transport

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"math/rand/v2"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
	"octact/core/internal/identity"
	p "octact/core/internal/protocol"
)

const (
	pairALPN    = "octact-pair/1"
	sessionALPN = "octact/1"
	firstWait   = 5 * time.Second
	stall       = 10 * time.Second
)

// Bound unclassified handshakes before TLS parsing. The ordinary ALPN has
// its own concurrency budget, never a debit against pairing attempt rates.
type slots struct {
	mu    sync.Mutex
	total int
	byIP  map[string]int
}

func (s *slots) take(ip string, total, perIP int) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.total >= total || s.byIP[ip] >= perIP {
		return nil, limited
	}
	if s.byIP == nil {
		s.byIP = make(map[string]int)
	}
	s.total++
	s.byIP[ip]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.total--
		s.byIP[ip]--
		if s.byIP[ip] == 0 {
			delete(s.byIP, ip)
		}
	}, nil
}

type link struct {
	*lease
	tcp     net.Conn
	mux     *yamux.Session
	control *yamux.Stream
}

func (l *link) close() {
	l.release()
	l.tcp.Close()
	l.mux.Close()
}

func (n *Node) config(proto string, check func(string) error) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{n.store.Certificate()},
		MinVersion:   tls.VersionTLS13, MaxVersion: tls.VersionTLS13, SessionTicketsDisabled: true,
		NextProtos: []string{proto}, Time: n.now, ClientAuth: tls.RequireAnyClientCert,
		// Self-signed peers have no DNS name. Never use this config without the
		// complete leaf validation and per-direction pin decision below.
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if cs.Version != tls.VersionTLS13 || cs.DidResume || cs.NegotiatedProtocol != proto {
				return auth
			}
			now := n.now()
			if _, err := identity.VerifyLeaf([]*x509.Certificate{n.store.Certificate().Leaf}, now); err != nil {
				return auth
			}
			fp, err := identity.VerifyLeaf(cs.PeerCertificates, now)
			if err != nil || fp == n.store.Fingerprint() {
				return auth
			}
			return check(fp)
		},
	}
}

// Yamux uses ConnectionWriteTimeout for ping responses too. Keep its 45s
// ping budget, but independently bound every underlying network write.
type boundedConn struct{ *tls.Conn }

func (c boundedConn) Write(b []byte) (int, error) {
	if err := c.SetWriteDeadline(time.Now().Add(stall)); err != nil {
		return 0, err
	}
	return c.Conn.Write(b)
}

func (n *Node) open(ctx context.Context, tcp net.Conn, in, pair bool, r identity.Peer) (*link, error) {
	success := false
	defer func() {
		if !success {
			tcp.Close()
		}
	}()
	local, e1 := endpoint(tcp.LocalAddr().String())
	remote, e2 := endpoint(tcp.RemoteAddr().String())
	if e1 != nil || e2 != nil {
		return nil, auth
	}
	var l *lease
	var reservation *attempt
	var admissionErr error
	var releaseNormal func()
	defer func() {
		if releaseNormal != nil {
			releaseNormal()
		}
	}()
	check := func(fp string) error {
		if in {
			if pair {
				if err := n.charge(ctx, reservation, fp); err != nil {
					return err
				}
				r.FP = fp
			} else {
				n.mu.Lock()
				r, _ = n.lookup(true, fp)
				n.mu.Unlock()
			}
		}
		if r.FP != fp {
			return auth
		}
		var err error
		l, err = n.acquire(ctx, in, pair, r)
		return err
	}
	defer func() {
		if !success && l != nil {
			l.release()
		}
	}()
	var conn *tls.Conn
	var progress *PairProgress
	var reader *handshakeReader
	if in {
		n.mu.Lock()
		allow := n.allowed("listen", identity.Peer{Name: local.String()})
		n.mu.Unlock()
		if !allow {
			return nil, auth
		}
		ip := remote.Addr().String()
		release, err := n.ingress.take(ip, 64, 16)
		if err != nil {
			return nil, err
		}
		defer release()
		cfg := n.config(sessionALPN, check)
		cfg.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			if len(hello.SupportedProtos) != 1 {
				return nil, auth
			}
			switch hello.SupportedProtos[0] {
			case pairALPN:
				reservation, admissionErr = n.reserve(ctx, ip)
				if admissionErr != nil {
					return nil, admissionErr
				}
				pair = true
				return n.config(pairALPN, check), nil
			case sessionALPN:
				releaseNormal, admissionErr = n.normal.take(ip, 32, 8)
				return nil, admissionErr
			default:
				return nil, auth
			}
		}
		conn = tls.Server(tcp, cfg)
	} else {
		if !slices.Contains(r.Endpoints, remote.String()) {
			return nil, auth
		}
		proto := sessionALPN
		if pair {
			proto = pairALPN
		}
		var stream net.Conn = tcp
		if pair && r.Overlay {
			progress = pairProgress(ctx)
			if progress != nil {
				progress.stage("tls")
				progress.handshakes++
				reader = &handshakeReader{Conn: tcp}
				stream = reader
			}
		}
		conn = tls.Client(stream, n.config(proto, check))
	}
	hs, cancel := context.WithTimeout(ctx, firstWait)
	defer cancel()
	startTLS := time.Now()
	handshakeErr := conn.HandshakeContext(hs)
	if c, ok := tcp.(*overlayConn); ok && c.trace != nil {
		c.trace.tls.Add(elapsed(startTLS))
	}
	if admissionErr != nil {
		return nil, admissionErr
	}
	if progress != nil && handshakeErr != nil {
		if timedOut(handshakeErr) {
			// No response bytes, certificate check or application write on this socket.
			progress.silent = hs.Err() == context.DeadlineExceeded && ctx.Err() == nil && !reader.received && l == nil
		}
		return nil, pairIO(ctx, handshakeErr)
	}
	if handshakeErr != nil || l == nil || !l.valid() {
		return nil, auth
	}
	progress.stage("control")
	context.AfterFunc(l.ctx, func() { tcp.Close() })
	cfg := yamux.DefaultConfig()
	if in && !pair {
		// Advertise more receive credit for uploads on authenticated links.
		// Yamux replenishes at half-window. Application queues and pacing
		// remain independent of this transport-level limit.
		cfg.MaxStreamWindowSize = 1 << 20
	}
	cfg.AcceptBacklog = 9
	cfg.LogOutput = io.Discard
	cfg.KeepAliveInterval = 15 * time.Second
	cfg.ConnectionWriteTimeout = 45 * time.Second
	cfg.StreamOpenTimeout = firstWait
	cfg.StreamCloseTimeout = 3 * time.Second
	start := yamux.Client
	if in {
		start = yamux.Server
	}
	mux, err := start(boundedConn{conn}, cfg)
	if err != nil {
		return nil, auth
	}
	var control *yamux.Stream
	deadline := time.Now().Add(firstWait)
	first, stop := context.WithDeadline(l.ctx, deadline)
	defer stop()
	if in {
		control, err = mux.AcceptStreamWithContext(first)
	} else {
		// OpenStream has no context parameter. Bound its synchronous write by
		// the existing first-frame deadline on the outgoing temporary link.
		if progress != nil {
			disarm := context.AfterFunc(first, func() { tcp.Close() })
			control, err = mux.OpenStream()
			if !disarm() {
				err = first.Err()
			}
		} else {
			control, err = mux.OpenStream()
		}
	}
	if err == nil && control != nil && control.StreamID() == 1 {
		err = control.SetDeadline(deadline)
	} else if err == nil {
		err = p.ErrStream
	}
	if err != nil {
		tcp.Close()
		mux.Close()
		if progress != nil && (timedOut(err) || ctx.Err() != nil) {
			return nil, pairIO(ctx, err)
		}
		// A TLS 1.3 client may receive the final peer rejection while opening
		// stream 1. Until hello completes there is no authenticated RPC stream.
		if !in && !pair {
			return nil, auth
		}
		return nil, p.ErrStream
	}
	success = true
	return &link{l, tcp, mux, control}, nil
}

func (n *Node) dial(ctx context.Context, r identity.Peer, pair bool) (*link, error) {
	var d = net.Dialer{Timeout: 2 * time.Second}
	var lan LANHost
	if r.LAN {
		provider, ok := n.gate.(interface{ LAN() LANHost })
		if !ok || provider.LAN() == nil {
			return nil, unreachable
		}
		lan = provider.LAN()
	}
	for _, ep := range n.candidates(r) {
		a, err := endpoint(ep)
		if err != nil {
			return nil, auth
		}
		if r.LAN {
			local, ok := lanSource(lan, a.Addr())
			if !ok {
				continue
			}
			d.LocalAddr = &net.TCPAddr{IP: local.AsSlice()}
		}
		start := time.Now()
		var conn net.Conn
		if r.Overlay {
			dialer, ok := n.gate.(interface {
				DialOverlay(context.Context, string, string, string) (net.Conn, error)
			})
			if !ok {
				return nil, unreachable
			}
			if t := pairProgress(ctx); pair && t != nil {
				t.stage("dial")
				if t.dials >= maxPairDials || !time.Now().Before(t.dialUntil) {
					return nil, unreachable
				}
				t.dials++
				trial, stop := context.WithDeadline(ctx, t.dialUntil)
				conn, err = dialer.DialOverlay(trial, r.Name, r.FP, a.String())
				if err == nil && trial.Err() != nil {
					conn.Close()
					err = trial.Err()
				}
				stop()
			} else {
				conn, err = dialer.DialOverlay(ctx, r.Name, r.FP, a.String())
			}
		} else {
			conn, err = d.DialContext(ctx, "tcp", a.String())
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			n.mu.Lock()
			delete(n.routes, r.FP+ep)
			n.mu.Unlock()
			continue
		}
		l, err := n.open(ctx, conn, false, pair, r)
		if err == nil {
			n.remember(r.FP, ep, time.Since(start))
		}
		return l, err
	}
	return nil, unreachable
}

// Accept takes ownership of one already accepted private TCP connection.
// Pairing never returns a session. On success the caller owns the session.
func (n *Node) Accept(ctx context.Context, tcp net.Conn) (*Session, error) {
	ctx, done, err := n.begin(ctx)
	if err != nil {
		tcp.Close()
		return nil, err
	}
	l, err := n.open(ctx, tcp, true, false, identity.Peer{})
	if err != nil {
		done()
		return nil, err
	}
	context.AfterFunc(l.ctx, done)
	if l.pair {
		defer l.close()
		return nil, l.complete()
	}
	return l.hello()
}

func (n *Node) Connect(ctx context.Context, alias string) (*Session, error) {
	return n.connect(ctx, alias, false)
}

func (n *Node) dialSession(ctx context.Context, alias string) (*Session, error) {
	n.mu.Lock()
	r, ok := n.lookup(false, alias)
	allow := ok && n.allowed("outbound", r)
	n.mu.Unlock()
	if !allow {
		return nil, denied
	}
	l, err := n.dial(ctx, r, false)
	if err != nil {
		return nil, err
	}
	return l.hello()
}

func backoff(failures int) time.Duration {
	base := time.Second * time.Duration(min(30, 1<<min(failures, 5)))
	return base + rand.N(base/5+1)
}

// Reconnect retries only a failed TCP dial. It cannot replay an RPC.
func (n *Node) Reconnect(ctx context.Context, alias string) (*Session, error) {
	return n.connect(ctx, alias, true)
}

func (n *Node) connect(parent context.Context, alias string, retry bool) (*Session, error) {
	ctx, done, err := n.begin(parent)
	if err != nil {
		return nil, err
	}
	for i := 0; ; i++ {
		if retry {
			select {
			case <-ctx.Done():
				done()
				return nil, ctx.Err()
			case <-time.After(backoff(i)):
			}
		}
		s, err := n.dialSession(ctx, alias)
		if err == nil {
			context.AfterFunc(s.ctx, done)
			return s, nil
		}
		if !retry || err != unreachable || ctx.Err() != nil {
			done()
			return nil, err
		}
	}
}
