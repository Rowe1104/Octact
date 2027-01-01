//go:build octact_native

package node

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/protocol"
	"octact/core/internal/transport"
	"octact/core/ports"
)

const (
	redeemPath      = "/v2/invite/redeem"
	receiptPath     = "/v2/invite/receipt"
	grantStatusPath = "/v2/invite/status"
	inviteScheme    = "Octact-Invite-1 "
	grantScheme     = "Octact-Grant-1 "
	epochHeader     = "X-Octact-Invite-ID"
	expiryHeader    = "X-Octact-Invite-Expires"
	callerHeader    = "X-Octact-Peer"
	peerTCPHeader   = "X-Octact-Peer-TCP"
)

type invitations struct {
	*config.Pairings
	e        *Engine
	outbound sync.Mutex
	slots    chan struct{}
}

func (e *Engine) StartInviteTCP(ctx context.Context, local, remote, peer string) error {
	if e.lan != nil || ports.StatusOnly(e.native) || !config.ValidFingerprint(peer) {
		return protocol.ErrParams
	}
	pair, err := transport.NewInviteTCP(local, remote)
	if err != nil {
		return err
	}
	return e.start(ctx, startOptions{endpoint: &inviteEndpoint{
		peer: peer, path: inviteTCP{pair}, dialer: pair.Dialer(),
	}})
}

type inviteTCP struct{ *transport.InviteTCP }

func (p inviteTCP) listen(ctx context.Context, _ *tls.Config) (net.Listener, error) {
	return p.Listen(ctx)
}

func (e *Engine) openInvites() (inviteHandler, error) {
	if e.endpoint != nil {
		open := e.store.OpenTCPPairings
		if e.endpoint.dialQUIC != nil {
			open = e.store.OpenQUICPairings
		}
		p, err := open()
		if err != nil {
			return nil, err
		}
		return &invitations{Pairings: p, e: e, slots: make(chan struct{}, 3)}, nil
	}
	bind, err := netip.ParseAddrPort(e.boundConfig)
	if err != nil || !bind.Addr().IsLoopback() || bind.Addr().Is4In6() || bind.Addr().Zone() != "" ||
		!config.InviteEndpoint(e.addr) || e.lan != nil || ports.StatusOnly(e.native) {
		return nil, nil
	}
	p, err := e.store.OpenPairings()
	if err != nil {
		return nil, err
	}
	return &invitations{Pairings: p, e: e}, nil
}

// Pairings returns ErrInvalid for a rejected write or a verified unchanged
// snapshot. Any other write failure may follow a successful rename.
func inviteWriteError(err error) error {
	if err == config.ErrInvalid {
		return protocol.ErrIO
	}
	return protocol.ErrOutcomeUnknown
}

func (s *invitations) addresses() config.InviteAddresses {
	ep := s.e.endpoint
	if ep == nil {
		return config.InviteAddresses{TCP: s.e.addr}
	}
	if ep.dialQUIC != nil {
		return config.InviteAddresses{UDP: s.e.addr, PeerUDP: ep.path.Remote()}
	}
	return config.InviteAddresses{TCP: s.e.addr, PeerTCP: ep.path.Remote()}
}

func (s *invitations) local(ctx context.Context, action string, data json.RawMessage) (any, string, error) {
	if !s.Active() {
		return nil, "", protocol.ErrIO
	}
	obj, err := protocol.ParseStrictJSON(data, 2048)
	if err != nil || len(obj) != 1 {
		return nil, "", protocol.ErrParams
	}
	self := s.e.store.Settings().NodeID
	if action == "invite_redeem" || action == "invite_recover" {
		card, _ := obj["card"].(string)
		parse := config.ParseInvite
		if s.e.endpoint != nil {
			parse = config.ParseTCPInvite
			if s.e.endpoint.dialQUIC != nil {
				parse = config.ParseQUICInvite
			}
		}
		i, err := parse(card, self, time.Now())
		if err != nil {
			return nil, "", protocol.ErrAuth
		}
		// Don't let a delayed reply replace a newer grant or undo a forget.
		if !s.outbound.TryLock() {
			return nil, i.Issuer, protocol.ErrBusy
		}
		defer s.outbound.Unlock()
		err = s.receive(ctx, i, action == "invite_recover")
		if err != nil {
			return nil, i.Issuer, err
		}
		return result{"peer": i.Issuer, "id": i.ID}, i.Issuer, nil
	}
	peer, _ := obj["peer"].(string)
	if !config.ValidFingerprint(peer) || peer == self {
		return nil, "", protocol.ErrParams
	}
	if s.e.endpoint != nil && peer != s.e.endpoint.peer {
		return nil, peer, protocol.ErrAuth
	}
	switch action {
	case "invite_issue":
		if s.e.endpoint != nil && !s.e.endpoint.path.Available() {
			return nil, peer, protocol.ErrUnreachable
		}
		i, err := s.IssueAt(peer, s.addresses())
		if err != nil {
			return nil, peer, inviteWriteError(err)
		}
		return result{"card": i.Code()}, peer, nil
	case "invite_forget", "invite_revoke":
		if action == "invite_forget" {
			if !s.outbound.TryLock() {
				return nil, peer, protocol.ErrBusy
			}
			defer s.outbound.Unlock()
		}
		if err := s.Remove(peer, action == "invite_revoke"); err != nil {
			return nil, peer, inviteWriteError(err)
		}
		return result{"ok": true}, peer, nil
	case "invite_status":
		g, ok := s.Outbound(peer)
		if !ok {
			return nil, peer, protocol.ErrNotFound
		}
		st, err := s.status(ctx, peer, g)
		return st, peer, err
	default:
		return nil, peer, protocol.ErrUnavailable
	}
}

// Only these private messages cross the peer TLS channel. A receipt never
// reaches the CLI and a status response carries no business capabilities.
type receipt struct {
	Issuer string `json:"issuer"`
	Peer   string `json:"peer"`
	ID     string `json:"id"`
	Token  string `json:"token"`
}

func (s *invitations) serve(w http.ResponseWriter, r *http.Request) {
	// A status lab may destroy the private instance immediately after Stop.
	// HTTP Server.Close alone doesn't join a late handler (including audit).
	if ep := s.e.endpoint; ep != nil && ep.allowLocal != nil {
		if !s.e.beginTransfer() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		defer s.e.transfers.Done()
	}
	start := time.Now()
	w.Header().Set("Connection", "close")
	w.Header().Set("Cache-Control", "no-store")
	action, source, code := "unknown", "remote:unknown", protocol.ErrAuth.Error()
	defer func() {
		s.e.log.Record(audit.DirectionInbound, source, "local", action, time.Since(start), code)
	}()
	switch r.URL.Path {
	case redeemPath:
		action = "invite_redeem"
	case receiptPath:
		action = "invite_recover"
	case grantStatusPath:
		action = "invite_status"
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var mark func(string)
	if ep := s.e.endpoint; ep != nil && ep.dialQUIC != nil {
		stream, ok := r.Context().Value(peerConnKey{}).(*inviteQUICStream)
		if !ok || !stream.valid() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		state := stream.session.ConnectionState().TLS
		r.TLS = &state
		if ep.trace != nil {
			mark = func(step string) { ep.trace(action, step) }
			stream.trace.Store(&mark)
			mark("request_received")
		}
	}
	if r.TLS == nil || r.TLS.Version != tls.VersionTLS13 || r.TLS.DidResume ||
		len(r.Header.Values(callerHeader)) != 1 || !verifiedCaller(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	peer := r.Header.Get(callerHeader)
	source = "remote:" + peer
	ep := s.e.endpoint
	if ep != nil && (peer != ep.peer || !ep.path.Available()) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if ep != nil && ep.dialQUIC == nil {
		if !exactHeader(r.Header, peerTCPHeader, ep.path.Remote()) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	} else if len(r.Header.Values(peerTCPHeader)) != 0 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Host != s.e.addr || r.RequestURI != r.URL.Path || r.ContentLength != 0 || len(r.TransferEncoding) != 0 ||
		len(r.Header.Values("Authorization")) != 1 || len(r.Header.Values(epochHeader)) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	value, err := s.answer(r, peer)
	if err != nil {
		if err == protocol.ErrAuth {
			w.WriteHeader(http.StatusUnauthorized)
		} else {
			code = err.Error()
			w.WriteHeader(http.StatusInternalServerError)
		}
		return
	}
	if mark != nil {
		switch action {
		case "invite_redeem":
			// Exchange returned only after the pairing snapshot was committed.
			mark("grant_persisted")
		case "invite_recover":
			mark("receipt_found")
		case "invite_status":
			mark("status_checked")
		}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		code = protocol.ErrIO.Error()
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err = w.Write(raw); err != nil {
		code = protocol.ErrIO.Error()
		return
	}
	if mark != nil {
		mark("response_buffered")
	}
	code = ""
}

func (s *invitations) answer(r *http.Request, peer string) (any, error) {
	id, auth := r.Header.Get(epochHeader), r.Header.Get("Authorization")
	if r.URL.Path == grantStatusPath {
		token, ok := strings.CutPrefix(auth, grantScheme)
		g := config.Grant{ID: id, InviteAddresses: s.addresses(), Token: token}
		if !ok || r.Method != http.MethodGet || len(r.Header.Values(expiryHeader)) != 0 || !s.Accepts(peer, g) {
			return nil, protocol.ErrAuth
		}
		status, err := s.e.localStatus()
		if err != nil || !validStatusText(status.Name, status.Hostname, status.Shell, status.Version) {
			return nil, protocol.ErrIO
		}
		// Both the overview and the interface snapshot may block. Check
		// the grant last so revocations during either operation win.
		if (s.e.endpoint != nil && !s.e.endpoint.path.Available()) || !s.Accepts(peer, g) {
			return nil, protocol.ErrAuth
		}
		if ep := s.e.endpoint; ep != nil && ep.allowLocal != nil && config.InviteEndpoint(s.e.addr) {
			// The loopback rehearsal never exports the host or shell name.
			status.Hostname, status.Shell = "fixture", "synthetic"
		}
		return status.peerStatus, nil
	}
	secret, ok := strings.CutPrefix(auth, inviteScheme)
	exp, err := strconv.ParseInt(r.Header.Get(expiryHeader), 10, 64)
	if !ok || r.Method != http.MethodPost || err != nil || !exactHeader(r.Header, expiryHeader, strconv.FormatInt(exp, 10)) {
		return nil, protocol.ErrAuth
	}
	i := config.Invite{ID: id, Issuer: s.e.store.Settings().NodeID, Peer: peer, InviteAddresses: s.addresses(), Secret: secret, Expires: exp}
	if r.URL.Path == redeemPath {
		if !s.e.enter() {
			return nil, protocol.ErrBusy
		}
		defer s.e.leave()
	}
	lookup := r.URL.Path == receiptPath
	var g config.Grant
	if ep := s.e.endpoint; ep != nil && ep.allowLocal != nil {
		// Only a disposable field endpoint has a time-bounded pairing phase.
		path, ok := ep.path.(interface{ pairingWindow() (time.Time, func()) })
		if !ok {
			return nil, protocol.ErrAuth
		}
		until, granted := path.pairingWindow()
		g, err = s.ExchangeBefore(r.Context(), until, i, lookup)
		if err == nil && !lookup && granted != nil {
			granted()
		}
	} else {
		g, err = s.Exchange(i, lookup)
	}
	if err == config.ErrInvite {
		return nil, protocol.ErrAuth
	}
	if err != nil {
		return nil, inviteWriteError(err)
	}
	return receipt{Issuer: i.Issuer, Peer: peer, ID: g.ID, Token: g.Token}, nil
}
