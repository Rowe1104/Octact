package direct

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sync"
	"time"

	"github.com/quic-go/quic-go"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

// Source collects a fresh local snapshot only after authenticating a request.
// It must honor cancellation during shutdown.
type Source func(context.Context) (protocol.PeerStatus, error)

type Server struct {
	addr   netip.AddrPort
	stop   func()
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

func (s *Server) Addr() netip.AddrPort { return s.addr }

// Shutdown stops accepting, drains existing requests and cancels them at
// the deadline. Calling Shutdown again can wait for the final cleanup.
func (s *Server) Shutdown(ctx context.Context) error {
	s.stop()
	select {
	case <-s.done:
		return s.err
	case <-ctx.Done():
		s.cancel()
		return ctx.Err()
	}
}

type serveConn func(context.Context)

// Listen binds one explicit loopback entry. Port zero requests an ephemeral
// port. Either endpoint can serve independently of its outbound probes.
func Listen(transport string, bind netip.AddrPort, local *config.Store, peerID string, source Source) (*Server, error) {
	f := family(bind.Addr())
	if f == "" || local == nil || !config.ValidFingerprint(peerID) || source == nil {
		return nil, protocol.ErrParams
	}
	conf := pinned(local.Certificate(), peerID)
	handle := func(ctx context.Context, ch channel) {
		serveStatus(ctx, ch, local, peerID, source)
	}
	switch transport {
	case "tcp":
		l, err := net.ListenTCP("tcp"+f, net.TCPAddrFromAddrPort(bind))
		if err != nil {
			return nil, err
		}
		addr := l.Addr().(*net.TCPAddr).AddrPort()
		return start(addr, l, nil, func() (serveConn, error) {
			raw, err := l.AcceptTCP()
			if err != nil {
				return nil, err
			}
			return func(ctx context.Context) {
				defer raw.Close()
				stop := context.AfterFunc(ctx, func() { raw.Close() })
				defer stop()
				conn := tls.Server(raw, conf)
				if conn.HandshakeContext(ctx) == nil {
					handle(ctx, conn)
					conn.Close()
				}
			}, nil
		}), nil
	case "quic":
		udp, err := listenUDP(bind, netip.AddrPort{})
		if err != nil {
			return nil, err
		}
		l, err := quic.Listen(udp, conf, streamConfig())
		if err != nil {
			udp.Close()
			return nil, err
		}
		addr := udp.LocalAddr().(*net.UDPAddr).AddrPort()
		return start(addr, l, udp, func() (serveConn, error) {
			conn, err := l.Accept(context.Background())
			if err != nil {
				return nil, err
			}
			return func(ctx context.Context) {
				defer conn.CloseWithError(0, "done")
				stop := context.AfterFunc(ctx, func() { conn.CloseWithError(1, "timeout") })
				defer stop()
				stream, err := conn.AcceptStream(ctx)
				if err != nil {
					return
				}
				handle(ctx, stream)
				stream.Close()
				// Closing a QUIC connection immediately can discard the final
				// stream bytes. The client closes after reading the response.
				select {
				case <-conn.Context().Done():
				case <-ctx.Done():
				}
			}, nil
		}), nil
	default:
		return nil, protocol.ErrParams
	}
}

// A listener deadline can expire independently of the caller's context.
// For TCP, only let net classify an actual accept system error (including
// descriptor exhaustion). Never trust a temporary flag on an arbitrary error.
func retryAccept(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrPermission) {
		return false
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var op *net.OpError
	if !errors.As(err, &op) || op.Op != "accept" || (op.Net != "tcp" && op.Net != "tcp4" && op.Net != "tcp6") {
		return false
	}
	_, system := op.Err.(*os.SyscallError)
	return system && op.Temporary()
}

// The UDP socket must remain open while accepted streams finish draining.
func start(addr netip.AddrPort, listener, socket io.Closer, accept func() (serveConn, error)) *Server {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{addr: addr, done: make(chan struct{}), cancel: cancel}
	// Stop retrying immediately while active requests are still draining.
	stopping := make(chan struct{})
	s.stop = sync.OnceFunc(func() {
		close(stopping)
		listener.Close()
	})
	go func() {
		defer close(s.done)
		defer cancel()
		if socket != nil {
			defer socket.Close()
		}
		defer s.stop()
		var active sync.WaitGroup
		defer active.Wait()
		slots := make(chan struct{}, 32)
		var delay time.Duration
		for {
			work, err := accept()
			if err != nil {
				if errors.Is(err, net.ErrClosed) || errors.Is(err, quic.ErrServerClosed) {
					return
				}
				if !retryAccept(err) {
					s.err = err
					return
				}
				delay = min(max(5*time.Millisecond, 2*delay), time.Second)
				select {
				case <-stopping:
					return
				case <-time.After(delay):
					continue
				}
			}
			delay = 0
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				work(ctx)
				return
			}
			active.Go(func() {
				defer func() { <-slots }()
				trial, end := context.WithTimeout(ctx, timeout)
				defer end()
				work(trial)
			})
		}
	}()
	return s
}

// One bounded HTTP/1 exchange, never a general RPC or management endpoint.
func serveStatus(ctx context.Context, ch io.ReadWriter, local *config.Store, peerID string, source Source) {
	req, err := http.ReadRequest(bufio.NewReader(io.LimitReader(ch, maxStatus)))
	if err != nil {
		return
	}
	var body []byte
	var code int
	switch {
	case req.Method != http.MethodGet || req.RequestURI != statusPath ||
		req.ContentLength != 0 || len(req.TransferEncoding) != 0:
		code = http.StatusBadRequest
	case len(req.Header.Values("X-Octact-Peer")) != 1 || req.Header.Get("X-Octact-Peer") != peerID ||
		len(req.Header.Values("Authorization")) != 1 || !local.AcceptsBearer(req.Header.Get("Authorization")):
		code = http.StatusUnauthorized
	default:
		snapshot, err := source(ctx)
		if err == nil {
			body, err = json.Marshal(snapshot)
		}
		code = http.StatusOK
		if err != nil || len(body) >= maxStatus {
			body = nil
			code = http.StatusInternalServerError
		}
	}
	res := &http.Response{
		ProtoMajor: 1, ProtoMinor: 1, StatusCode: code, Close: true,
		Header:        http.Header{"Content-Type": {"application/json"}, "Cache-Control": {"no-store"}},
		ContentLength: int64(len(body)), Body: io.NopCloser(bytes.NewReader(body)),
	}
	res.Write(ch)
}
