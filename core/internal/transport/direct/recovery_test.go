package direct

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/quic-go/quic-go"

	"octact/core/internal/protocol"
)

type fakeListener chan struct{}

func (l fakeListener) Close() error { close(l); return nil }

type temporaryAcceptError struct{}

func (temporaryAcceptError) Error() string   { return "temporary accept failure" }
func (temporaryAcceptError) Timeout() bool   { return false }
func (temporaryAcceptError) Temporary() bool { return true }

func TestAcceptRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls []time.Time
		var served int
		fatal := errors.New("permanent accept failure")
		s := start(netip.AddrPort{}, make(fakeListener), nil, func() (serveConn, error) {
			calls = append(calls, time.Now())
			switch len(calls) {
			case 1, 2, 4:
				return nil, fmt.Errorf("accept: %w", temporaryAcceptError{})
			case 3:
				return func(context.Context) { served++ }, nil
			default:
				return nil, fatal
			}
		})
		await(t, s.done)
		if err := s.Shutdown(t.Context()); !errors.Is(err, fatal) || served != 1 || len(calls) != 5 {
			t.Fatalf("accepts=%d served=%d shutdown=%v", len(calls), served, err)
		}
		first := calls[1].Sub(calls[0])
		if first <= 0 || calls[2].Sub(calls[1]) <= first || calls[4].Sub(calls[3]) != first {
			t.Fatal("missing accept backoff or reset", calls)
		}
	})
}

func TestAcceptShutdownDuringBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		closed := make(fakeListener)
		calls := 0
		s := start(netip.AddrPort{}, closed, nil, func() (serveConn, error) {
			calls++
			if calls > 1 {
				return nil, net.ErrClosed
			}
			return nil, os.ErrDeadlineExceeded
		})
		synctest.Wait()
		now := time.Now()
		if err := s.Shutdown(t.Context()); err != nil || calls != 1 || time.Since(now) != 0 {
			t.Fatal("shutdown did not interrupt backoff", err, calls, time.Since(now))
		}
	})
}

type failedWriter struct {
	datagram
	writes *atomic.Int32
	err    error
}

func (w failedWriter) WriteTo(b []byte, _ net.Addr) (int, error) {
	if w.writes.Add(1) == 1 {
		return 0, w.err
	}
	return len(b), nil // A later CONNECTION_CLOSE must not replace the first result.
}

func TestFirstUDPWrite(t *testing.T) {
	a, b := identity(t, "调用端"), identity(t, "服务端")
	tcp, target := serve(t, "tcp", loop4, b, a, nil)
	target.QUIC, _ = udpSink(t)
	write := func(err error) error { return &net.OpError{Op: "write", Net: "udp4", Err: err} }
	for _, tc := range []struct {
		name     string
		err      error
		fallback bool
	}{
		{"network", write(io.ErrShortWrite), true},
		{"unknown", errors.New("write udp4: short write"), false},
		{"permission", write(os.ErrPermission), false},
		{"cancel", write(context.Canceled), false},
		{"auth", write(protocol.ErrAuth), false},
		{"certificate", write(&tls.CertificateVerificationError{Err: errors.New("certificate rejected")}), false},
		{"guard", write(protocol.ErrParams), false},
		{"protocol", &quic.TransportError{ErrorCode: quic.InternalError, ErrorMessage: "write udp4: short write"}, false},
		{"remote", &quic.TransportError{Remote: true, ErrorCode: quic.InternalError}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var writes atomic.Int32
			listen := func(bind, peer netip.AddrPort) (packets, error) {
				p, err := listenUDP(bind, peer)
				p.datagram = failedWriter{p.datagram, &writes, tc.err}
				return p, err
			}
			want := tc.err
			if errors.Is(want, protocol.ErrAuth) {
				want = protocol.ErrAuth
			}
			dst := target
			dst.TCP = netip.AddrPort{}
			got, err := probe(t.Context(), a, dst, listen)
			if got != (Result{}) || !errors.Is(err, want) || writes.Load() == 0 {
				t.Errorf("UDP only: writes=%d err=%v", writes.Load(), err)
			}
			writes.Store(0)
			dst.TCP = tcp.Addr()
			if !tc.fallback {
				dst.TCP = unusedTCP(t)
			}
			got, err = probe(t.Context(), a, dst, listen)
			if writes.Load() == 0 {
				t.Fatal("no UDP write")
			}
			if tc.fallback {
				if err != nil || got.Transport != "tcp" || got.Remote != tcp.Addr() || got.Status != snapshot(b) {
					t.Fatal("missing authenticated TCP fallback", err)
				}
			} else if got != (Result{}) || !errors.Is(err, want) {
				t.Fatal("lost terminal error", err)
			}
		})
	}
}
