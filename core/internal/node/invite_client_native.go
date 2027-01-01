//go:build octact_native

package node

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"sync/atomic"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
	"octact/core/internal/transport"
)

func (s *invitations) receive(ctx context.Context, i config.Invite, recoverReceipt bool) error {
	path := redeemPath
	if recoverReceipt {
		path = receiptPath
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+inviteTarget(i.InviteAddresses)+path, nil)
	if err != nil {
		return protocol.ErrParams
	}
	req.Header.Set("Authorization", inviteScheme+i.Secret)
	req.Header.Set(expiryHeader, strconv.FormatInt(i.Expires, 10))
	req.Header.Set(epochHeader, i.ID)
	var v receipt
	if err = s.request(req, i.Issuer, i.InviteAddresses, &v); err != nil {
		return err
	}
	if v.Issuer != i.Issuer || v.Peer != i.Peer || v.ID != i.ID || !config.ValidSecret(v.Token) || v.Token == i.Secret {
		if !recoverReceipt {
			return protocol.ErrOutcomeUnknown
		}
		return protocol.ErrAuth
	}
	if ep := s.e.endpoint; ep != nil && ep.trace != nil {
		ep.trace(inviteOperation(path), "receipt_verified")
	}
	if s.Remember(i.Issuer, config.Grant{ID: v.ID, InviteAddresses: i.InviteAddresses, Token: v.Token}) != nil {
		if ep := s.e.endpoint; ep != nil && ep.trace != nil {
			ep.trace(inviteOperation(path), "remember_failed")
		}
		return protocol.ErrOutcomeUnknown
	}
	if ep := s.e.endpoint; ep != nil && ep.trace != nil {
		ep.trace(inviteOperation(path), "grant_remembered")
	}
	return nil
}

func inviteOperation(path string) string {
	switch path {
	case redeemPath:
		return "invite_redeem"
	case receiptPath:
		return "invite_recover"
	case grantStatusPath:
		return "invite_status"
	default:
		return "unknown"
	}
}

func (s *invitations) status(ctx context.Context, issuer string, g config.Grant) (protocol.PeerStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, transport.StatusProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+inviteTarget(g.InviteAddresses)+grantStatusPath, nil)
	if err != nil {
		return protocol.PeerStatus{}, protocol.ErrParams
	}
	req.Header.Set("Authorization", grantScheme+g.Token)
	req.Header.Set(epochHeader, g.ID)
	var st protocol.PeerStatus
	if err = s.request(req, issuer, g.InviteAddresses, &st); err != nil {
		return protocol.PeerStatus{}, err
	}
	current, ok := s.Outbound(issuer)
	if !ok || current != g || st.NodeID != issuer {
		return protocol.PeerStatus{}, protocol.ErrAuth
	}
	if !config.Label(st.Name) || st.Version == "" || st.OS == "" || st.Arch == "" || st.CPUs < 1 {
		return protocol.PeerStatus{}, protocol.ErrParse
	}
	return st, nil
}

func inviteTarget(addr config.InviteAddresses) string {
	if addr.UDP != "" {
		return addr.UDP
	}
	return addr.TCP
}

// One fresh, non-resumable TLS connection per operation. RoundTrip does
// not follow redirects. Never share the legacy Bearer pool or retry a POST.
func (s *invitations) request(req *http.Request, issuer string, addr config.InviteAddresses, dst any) error {
	ctx := req.Context()
	if ep := s.e.endpoint; ep != nil {
		// A well-formed card or saved grant is not itself permission to
		// select a new destination, local listener or issuer.
		expected := config.InviteAddresses{TCP: ep.path.Remote(), PeerTCP: s.e.addr}
		if ep.dialQUIC != nil {
			expected = config.InviteAddresses{UDP: ep.path.Remote(), PeerUDP: s.e.addr}
		}
		if req.Host != ep.path.Remote() || addr != expected || issuer != ep.peer {
			return protocol.ErrAuth
		}
		select {
		case s.slots <- struct{}{}:
			defer func() { <-s.slots }()
		default:
			return protocol.ErrBusy
		}
		if ep.dialQUIC == nil {
			req.Header.Set(peerTCPHeader, addr.PeerTCP)
		}
	} else if addr != (config.InviteAddresses{TCP: req.Host}) || !config.InviteEndpoint(req.Host) || !config.ValidFingerprint(issuer) {
		return protocol.ErrAuth
	}
	req.Header.Set(callerHeader, s.e.store.Settings().NodeID)
	tlsCfg := pinnedTLSConfig(issuer)
	tlsCfg.MaxVersion = tls.VersionTLS13
	tlsCfg.SessionTicketsDisabled = true
	tlsCfg.Certificates = []tls.Certificate{s.e.store.Certificate()}
	tr := &http.Transport{
		DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 8192,
		DialTLSContext: func(_ context.Context, _, _ string) (net.Conn, error) {
			// net/http detaches its internal dial context. Keep the caller's
			// cutoff through both the P1 single-path dial and handshake.
			if ep := s.e.endpoint; ep != nil && ep.dialQUIC != nil {
				return ep.dialQUIC(ctx, tlsCfg)
			}
			raw, err := s.e.dialer.DialPath(ctx, transport.LAN, config.Host{LANAddr: req.Host})
			if err != nil {
				return nil, err
			}
			conn := tls.Client(raw, tlsCfg)
			if err = conn.HandshakeContext(ctx); err != nil {
				raw.Close()
				return nil, err
			}
			if ep := s.e.endpoint; ep != nil && !ep.path.Available() {
				conn.Close()
				return nil, protocol.ErrUnreachable
			}
			return conn, nil
		},
	}
	defer tr.CloseIdleConnections()
	var sent atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { sent.Store(true) }}
	var mark func(string)
	if ep := s.e.endpoint; ep != nil && ep.trace != nil {
		op := inviteOperation(req.URL.Path)
		mark = func(step string) { ep.trace(op, step) }
		trace.GotConn = func(info httptrace.GotConnInfo) {
			sent.Store(true)
			if stream, ok := info.Conn.(*inviteQUICStream); ok {
				stream.trace.Store(&mark)
			}
			mark("connection_ready")
		}
		trace.WroteRequest = func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				mark("request_written")
			} else {
				mark("request_write_failed")
			}
		}
		trace.GotFirstResponseByte = func() { mark("first_response_byte") }
		mark("request_start")
	}
	req = req.WithContext(httptrace.WithClientTrace(ctx, trace))
	res, err := tr.RoundTrip(req)
	uncertain := req.URL.Path == redeemPath && sent.Load()
	if err != nil {
		if mark != nil {
			mark(inviteFailureStep(ctx, err))
		}
		if uncertain {
			return protocol.ErrOutcomeUnknown
		}
		if errors.Is(err, errAuth) {
			return protocol.ErrAuth
		}
		if ctx.Err() == context.DeadlineExceeded {
			return protocol.ErrTimeout
		}
		if ctx.Err() != nil {
			return protocol.ErrCancelled
		}
		return protocol.ErrUnreachable
	}
	defer res.Body.Close()
	if mark != nil {
		mark("response_headers")
	}
	if res.StatusCode == http.StatusUnauthorized {
		if mark != nil {
			mark("authorization_denied")
		}
		return protocol.ErrAuth
	}
	if res.StatusCode == http.StatusNotFound {
		return protocol.ErrUnavailable
	}
	const limit = 16384
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(raw) > limit || res.StatusCode != http.StatusOK ||
		!exactHeader(res.Header, "Content-Type", "application/json") || !validInviteReply(raw, dst) {
		if mark != nil {
			mark("invalid_or_incomplete_response")
		}
		if uncertain {
			return protocol.ErrOutcomeUnknown
		}
		return protocol.ErrIO
	}
	if mark != nil {
		mark("response_checked")
	}
	return nil
}

// This private v1 schema is fixed. Require every field (including zero
// counters), exact names and types, and no extra, duplicate or null values.
func validInviteReply(raw []byte, dst any) bool {
	if _, err := protocol.ParseStrictJSON(raw, 16384); err != nil || json.Unmarshal(raw, dst) != nil {
		return false
	}
	canonical, err := json.Marshal(dst)
	return err == nil && bytes.Equal(raw, canonical)
}
