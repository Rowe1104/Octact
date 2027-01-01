//go:build octact_native

package node

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
	"octact/core/internal/transport"
	"octact/core/ports"
)

const inviteALPN = "octact/invite-quic-1"

func (e *Engine) StartInviteQUIC(ctx context.Context, local, remote, peer string) error {
	if e.lan != nil || ports.StatusOnly(e.native) || !config.ValidFingerprint(peer) {
		return protocol.ErrParams
	}
	pair, err := transport.NewInviteUDP(local, remote)
	if err != nil {
		return err
	}
	monitor, _ := e.native.(ports.InviteLinkMonitor)
	q := &inviteQUIC{InviteUDP: pair, monitor: monitor}
	return e.start(ctx, startOptions{endpoint: &inviteEndpoint{
		peer: peer, path: q, dialQUIC: q.dial, dialer: &transport.PeerDialer{},
	}})
}

// One socket and one reader for both directions. The QUIC transport owns
// all packet I/O, but the caller must close the supplied PacketConn.
type inviteQUIC struct {
	*transport.InviteUDP
	monitor   ports.InviteLinkMonitor
	tr        *quic.Transport
	ln        *quic.Listener
	closeOnce sync.Once
	closeErr  error
}

func inviteQUICConfig(incoming int64) *quic.Config {
	return &quic.Config{
		Versions:             []quic.Version{quic.Version1},
		HandshakeIdleTimeout: 2 * time.Second, MaxIdleTimeout: 5 * time.Second,
		MaxIncomingStreams: incoming, MaxIncomingUniStreams: -1,
		RequireStreamCreditRelease: true, Allow0RTT: false,
	}
}

func (q *inviteQUIC) listen(ctx context.Context, cfg *tls.Config) (net.Listener, error) {
	socket, err := q.Bind(ctx, q.monitor)
	if err != nil {
		return nil, err
	}
	return q.listenOn(socket, cfg)
}

func (q *inviteQUIC) listenOn(socket net.PacketConn, cfg *tls.Config) (net.Listener, error) {
	slots := make(chan struct{}, 5)
	q.tr = &quic.Transport{
		Conn: socket, DisableVersionNegotiationPackets: true,
		VerifySourceAddress: func(net.Addr) bool { return true },
		ConnContext: func(ctx context.Context, info *quic.ClientInfo) (context.Context, error) {
			if !info.AddrVerified || !q.Matches(socket.LocalAddr(), info.RemoteAddr) {
				return nil, errAuth
			}
			select {
			case slots <- struct{}{}:
				context.AfterFunc(ctx, func() { <-slots })
				return ctx, nil
			default:
				return nil, protocol.ErrBusy
			}
		},
	}
	cfg.NextProtos = []string{inviteALPN}
	var err error
	q.ln, err = q.tr.Listen(cfg, inviteQUICConfig(-1))
	if err != nil {
		q.Close()
		return nil, protocol.ErrUnreachable
	}
	return q, nil
}

func (q *inviteQUIC) Addr() net.Addr { return q.ln.Addr() }

func (q *inviteQUIC) Close() error {
	q.closeOnce.Do(func() {
		q.closeErr = errors.Join(q.tr.Close(), q.tr.Conn.Close())
	})
	return q.closeErr
}

// The server opens the only stream after verifying the client certificate.
// Its initial byte confirms acceptance before the client submits any secret.
// The remaining bytes carry exactly one HTTP/1 request and response.
const inviteReady byte = 1

func (q *inviteQUIC) Accept() (net.Conn, error) {
	for {
		c, err := q.ln.Accept(context.Background())
		if err != nil {
			return nil, err
		}
		s := &inviteQUICStream{session: c, pair: q.InviteUDP}
		if !s.valid() {
			c.CloseWithError(1, "")
			continue
		}
		// Give the client time to read the FIN, but never let a peer keep a
		// slot indefinitely by sending transport frames after the request.
		timer := time.AfterFunc(12*time.Second, func() { c.CloseWithError(0, "") })
		context.AfterFunc(c.Context(), func() { timer.Stop() })
		s.Stream, err = c.OpenStream()
		if err == nil {
			_, err = s.Write([]byte{inviteReady})
		}
		if err != nil {
			c.CloseWithError(1, "")
			continue
		}
		return s, nil
	}
}

func (q *inviteQUIC) dial(ctx context.Context, cfg *tls.Config) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !q.Available() {
		return nil, protocol.ErrUnreachable
	}
	cfg.NextProtos = []string{inviteALPN}
	c, err := q.tr.Dial(ctx, q.Peer(), cfg, inviteQUICConfig(1))
	if err != nil {
		return nil, inviteDialError(err)
	}
	s := &inviteQUICStream{session: c, pair: q.InviteUDP, client: true}
	stop := context.AfterFunc(ctx, func() { c.CloseWithError(0, "") })
	defer stop()
	s.Stream, err = c.AcceptStream(ctx)
	var ready [1]byte
	if err == nil {
		_, err = io.ReadFull(s, ready[:])
	}
	if err != nil || ready[0] != inviteReady || !s.valid() {
		c.CloseWithError(1, "")
		if err != nil {
			return nil, inviteDialError(err)
		}
		return nil, errAuth
	}
	return s, nil
}

func inviteDialError(err error) error {
	if te, ok := errors.AsType[*quic.TransportError](err); ok && te.ErrorCode.IsCryptoError() {
		return errAuth
	}
	return err
}

// Do not print raw net/http or QUIC errors. They may contain the URL, the
// peer address or untrusted connection-close text.
func inviteFailureStep(ctx context.Context, err error) string {
	switch ctx.Err() {
	case context.Canceled:
		return "caller_canceled"
	case context.DeadlineExceeded:
		return "caller_deadline"
	}
	if _, ok := errors.AsType[*quic.IdleTimeoutError](err); ok {
		return "quic_idle_timeout"
	}
	if _, ok := errors.AsType[*quic.HandshakeTimeoutError](err); ok {
		return "quic_handshake_timeout"
	}
	if errors.Is(err, errAuth) {
		return "authentication_failed"
	}
	return "roundtrip_failed"
}

type inviteQUICStream struct {
	*quic.Stream
	session *quic.Conn
	pair    *transport.InviteUDP
	client  bool
	once    sync.Once
	// net/http may close the stream concurrently with request processing.
	trace atomic.Pointer[func(string)]
}

func (s *inviteQUICStream) mark(step string) {
	if fn := s.trace.Load(); fn != nil {
		(*fn)(step)
	}
}

func (s *inviteQUICStream) Read(b []byte) (int, error) {
	n, err := s.Stream.Read(b)
	if err == io.EOF {
		s.mark("stream_eof")
	}
	return n, err
}

func (s *inviteQUICStream) Write(b []byte) (int, error) {
	n, err := s.Stream.Write(b)
	if err == nil && n == len(b) {
		s.mark("stream_write")
	} else {
		s.mark("stream_write_failed")
	}
	return n, err
}

func (s *inviteQUICStream) LocalAddr() net.Addr  { return s.session.LocalAddr() }
func (s *inviteQUICStream) RemoteAddr() net.Addr { return s.session.RemoteAddr() }

func (s *inviteQUICStream) valid() bool {
	st := s.session.ConnectionState()
	return !st.Used0RTT && st.TLS.HandshakeComplete && !st.TLS.DidResume &&
		st.TLS.Version == tls.VersionTLS13 && st.TLS.NegotiatedProtocol == inviteALPN &&
		s.pair.Matches(s.LocalAddr(), s.RemoteAddr())
}

func (s *inviteQUICStream) Close() error {
	s.once.Do(func() {
		s.CancelRead(0)
		// Close can also return nil after session shutdown. Do not infer
		// that a FIN reached the peer from the local return value.
		if err := s.Stream.Close(); err != nil {
			s.mark("send_close_error")
		} else {
			s.mark("send_close_ok")
		}
		if s.client {
			s.session.CloseWithError(0, "")
			s.mark("session_closed")
		}
	})
	return nil
}
