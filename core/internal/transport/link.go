package transport

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"math/rand/v2"
	"net"
	"slices"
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

type link struct {
	*lease
	tcp     *net.TCPConn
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

func (n *Node) open(ctx context.Context, tcp *net.TCPConn, in, pair bool, r identity.Peer) (*link, error) {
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
	check := func(fp string) error {
		if in {
			if pair {
				if err := n.charge(reservation, fp); err != nil {
					return err
				}
				r.FP = fp
			} else {
				n.mu.Lock()
				r = n.in.Peers[fp]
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
	if in {
		n.mu.Lock()
		allow := n.allowed("listen", identity.Peer{Name: local.String()})
		n.mu.Unlock()
		if !allow {
			return nil, auth
		}
		var reserveErr error
		reservation, reserveErr = n.reserve(remote.Addr().String())
		if reserveErr != nil {
			return nil, reserveErr
		}
		cfg := n.config(sessionALPN, check)
		cfg.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			if len(hello.SupportedProtos) != 1 {
				return nil, auth
			}
			switch hello.SupportedProtos[0] {
			case pairALPN:
				if reservation == nil {
					return nil, auth
				}
				pair = true
				return n.config(pairALPN, check), nil
			case sessionALPN:
				n.unreserve(reservation)
				return nil, nil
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
		conn = tls.Client(tcp, n.config(proto, check))
	}
	hs, cancel := context.WithTimeout(ctx, firstWait)
	defer cancel()
	if conn.HandshakeContext(hs) != nil || l == nil || !l.valid() {
		return nil, auth
	}
	context.AfterFunc(l.ctx, func() { tcp.Close() })
	cfg := yamux.DefaultConfig()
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
		control, err = mux.OpenStream()
	}
	if err != nil || control.StreamID() != 1 || control.SetDeadline(deadline) != nil {
		tcp.Close()
		mux.Close()
		return nil, p.ErrStream
	}
	success = true
	return &link{l, tcp, mux, control}, nil
}

func (n *Node) dial(ctx context.Context, r identity.Peer, pair bool) (*link, error) {
	var d net.Dialer
	for _, ep := range r.Endpoints {
		a, err := endpoint(ep)
		if err != nil {
			return nil, auth
		}
		conn, err := d.DialContext(ctx, "tcp", a.String())
		if err != nil {
			continue
		}
		return n.open(ctx, conn.(*net.TCPConn), false, pair, r)
	}
	return nil, unreachable
}

// Accept takes ownership of one already accepted private TCP connection.
// Pairing never returns a session. On success the caller owns the session.
func (n *Node) Accept(ctx context.Context, tcp *net.TCPConn) (*Session, error) {
	l, err := n.open(ctx, tcp, true, false, identity.Peer{})
	if err != nil {
		return nil, err
	}
	if l.pair {
		defer l.close()
		return nil, l.complete()
	}
	return l.hello()
}

func (n *Node) Connect(ctx context.Context, alias string) (*Session, error) {
	n.mu.Lock()
	r, ok := n.out.Peers[alias]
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
	for i := 0; ; i++ {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(backoff(i)):
		}
		s, err := n.Connect(ctx, alias)
		if err != unreachable {
			return s, err
		}
	}
}
