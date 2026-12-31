// Package direct exercises cold, mutually pinned v2 status requests on
// explicit loopback endpoints. It is independent of the node's route manager.
package direct

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/quic-go/quic-go"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

const (
	alpn       = "octact/direct-1"
	statusPath = "/v2/status"
	maxStatus  = 16 << 10
	timeout    = 5 * time.Second
)

// Target has independent, explicitly supplied entries. An absent entry is
// disabled. No lookup, proxy, discovery or port inference is permitted.
type Target struct {
	NodeID, Token string
	TCP, QUIC     netip.AddrPort
}

type Result struct {
	Status    protocol.PeerStatus
	Transport string
	Remote    netip.AddrPort
}

func family(ip netip.Addr) string {
	switch ip {
	case netip.AddrFrom4([4]byte{127, 0, 0, 1}):
		return "4"
	case netip.IPv6Loopback():
		return "6"
	}
	return ""
}

func pinned(cert tls.Certificate, id string) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		Certificates:       []tls.Certificate{cert},
		ClientAuth:         tls.RequireAnyClientCert,
		InsecureSkipVerify: true, // Replace public CA verification with the v2 pin check.
		VerifyConnection: func(cs tls.ConnectionState) error {
			if cs.NegotiatedProtocol != alpn || !config.MatchesPeer(cs, id) {
				return protocol.ErrAuth
			}
			return nil
		},
		NextProtos: []string{alpn},
	}
}

func streamConfig() *quic.Config {
	return &quic.Config{
		HandshakeIdleTimeout: timeout, MaxIdleTimeout: timeout,
		MaxIncomingStreams: 1, MaxIncomingUniStreams: -1, Allow0RTT: false,
	}
}

// Probe performs one read-only operation. Only a failed UDP connection attempt
// can fall back to an independently supplied TCP entry, never an identity or
// HTTP failure. The entire operation shares the caller's deadline.
func Probe(ctx context.Context, local *config.Store, target Target) (Result, error) {
	return probe(ctx, local, target, listenUDP)
}

func probe(ctx context.Context, local *config.Store, target Target, listen udpListener) (Result, error) {
	if local == nil || !config.ValidFingerprint(target.NodeID) || !config.ValidSecret(target.Token) ||
		!target.TCP.IsValid() && !target.QUIC.IsValid() {
		return Result{}, protocol.ErrParams
	}
	for _, addr := range []netip.AddrPort{target.QUIC, target.TCP} {
		if addr != (netip.AddrPort{}) && (family(addr.Addr()) == "" || addr.Port() == 0) {
			return Result{}, protocol.ErrParams
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	conf := pinned(local.Certificate(), target.NodeID)
	if target.QUIC.IsValid() {
		trial := ctx
		if target.TCP.IsValid() {
			deadline, _ := ctx.Deadline()
			var stop context.CancelFunc
			trial, stop = context.WithTimeout(ctx, min(time.Second, time.Until(deadline)/2))
			defer stop()
		}
		conn, closeConn, err := listen.dial(trial, target.QUIC, conf)
		if err == nil {
			defer closeConn()
			stream, err := conn.OpenStreamSync(ctx)
			if err != nil {
				return Result{}, fmt.Errorf("open status stream: %w", err)
			}
			defer stream.Close()
			return exchange(ctx, stream, local, target, "quic", target.QUIC)
		}
		if errors.Is(err, protocol.ErrAuth) {
			return Result{}, protocol.ErrAuth
		}
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		if !target.TCP.IsValid() || !udpUnavailable(err) {
			return Result{}, fmt.Errorf("QUIC connect: %w", err)
		}
	}
	dialer := tls.Dialer{
		Config: conf,
		NetDialer: &net.Dialer{
			LocalAddr: net.TCPAddrFromAddrPort(netip.AddrPortFrom(target.TCP.Addr(), 0)),
		},
	}
	conn, err := dialer.DialContext(ctx, "tcp"+family(target.TCP.Addr()), target.TCP.String())
	if err != nil {
		return Result{}, fmt.Errorf("TCP/TLS connect: %w", err)
	}
	defer conn.Close()
	return exchange(ctx, conn, local, target, "tcp", target.TCP)
}

func udpUnavailable(err error) bool {
	var code protocol.Code
	var cert *tls.CertificateVerificationError
	var transport *quic.TransportError
	if errors.Is(err, context.Canceled) || errors.Is(err, fs.ErrPermission) ||
		errors.As(err, &code) || errors.As(err, &cert) || errors.As(err, &transport) {
		return false
	}
	var op *net.OpError
	var handshake *quic.HandshakeTimeoutError
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &op) || errors.As(err, &handshake)
}

// A channel is either a TLS connection or a single authenticated QUIC stream.
// Interrupt both readers and writers even when cancellation has no deadline.
type channel interface {
	io.ReadWriter
	SetDeadline(time.Time) error
}

func exchange(ctx context.Context, ch channel, local *config.Store, target Target, transport string, addr netip.AddrPort) (Result, error) {
	stop := context.AfterFunc(ctx, func() { ch.SetDeadline(time.Now()) })
	defer stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+addr.String()+statusPath, nil)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Authorization", "Bearer "+target.Token)
	req.Header.Set("X-Octact-Peer", local.Settings().NodeID)
	req.Close = true
	status, err := roundTrip(ch, req, target.NodeID)
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if err != nil {
		return Result{}, fmt.Errorf("%s status: %w", transport, err)
	}
	return Result{Status: status, Transport: transport, Remote: addr}, nil
}

func roundTrip(ch io.ReadWriter, req *http.Request, pin string) (protocol.PeerStatus, error) {
	var empty protocol.PeerStatus
	if err := req.Write(ch); err != nil {
		return empty, err
	}
	res, err := http.ReadResponse(bufio.NewReader(io.LimitReader(ch, 2*maxStatus)), req)
	if err != nil {
		return empty, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return empty, protocol.ErrAuth
	}
	if res.StatusCode != http.StatusOK {
		return empty, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	if res.ContentLength < 1 {
		return empty, protocol.ErrParse
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxStatus))
	if err != nil {
		return empty, err
	}
	if len(body) >= maxStatus {
		return empty, protocol.ErrLimit
	}
	obj, err := protocol.ParseStrictJSON(body, maxStatus)
	if err != nil {
		return empty, err
	}
	var st protocol.PeerStatus
	if json.Unmarshal(body, &st) != nil || !config.Label(st.Name) || st.Version == "" {
		return empty, protocol.ErrParse
	}
	if obj["node_id"] != pin || st.NodeID != pin {
		return empty, protocol.ErrAuth
	}
	return st, nil
}
