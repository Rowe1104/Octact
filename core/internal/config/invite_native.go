//go:build octact_native

package config

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"octact/core/ports"
)

const (
	invitePrefix     = "octact://invite?v=1&"
	tcpInvitePrefix  = "octact://invite?v=2&"
	quicInvitePrefix = "octact://invite?v=3&"
	quicPairingFile  = "pairings-v3.json"
	tcpPairingFile   = "pairings-v2.json"
	inviteLife       = 5 * time.Minute
	pairingFile      = "pairings-v1.json"
	maxPeers         = 256
)

var ErrInvite = errors.New("ERR_AUTH")

// The original single-address cards are always loopback-only.
func InviteEndpoint(addr string) bool {
	ap, err := netip.ParseAddrPort(addr)
	return err == nil && ap.Port() != 0 && ap.String() == addr && ap.Addr().IsLoopback() &&
		!ap.Addr().Is4In6() && ap.Addr().Zone() == ""
}

// InvitePair validates both declared listeners without resolving names or
// consulting the network. Loopback fixtures cannot reach a real interface.
func InvitePair(local, remote string) (netip.AddrPort, netip.AddrPort, bool) {
	a, errA := netip.ParseAddrPort(local)
	b, errB := netip.ParseAddrPort(remote)
	valid := func(ap netip.AddrPort) bool {
		ip := ap.Addr()
		return ap.Port() != 0 && !ip.Is4In6() && ip.Zone() == "" && (ip.IsLoopback() || UsableIP(ip))
	}
	ok := errA == nil && errB == nil && a.String() == local && b.String() == remote &&
		valid(a) && valid(b) && a != b && a.Addr().BitLen() == b.Addr().BitLen() &&
		a.Addr().IsLoopback() == b.Addr().IsLoopback() && (a.Addr().IsLoopback() || a.Addr() != b.Addr())
	return a, b, ok
}

// InviteAddresses keeps TCP and QUIC credentials disjoint even for identical
// numeric endpoints. The original TCP snapshots retain their exact encoding.
type InviteAddresses struct {
	TCP     string `json:"tcp,omitempty"`
	PeerTCP string `json:"peer_tcp,omitempty"`
	UDP     string `json:"udp,omitempty"`
	PeerUDP string `json:"peer_udp,omitempty"`
}

func (a InviteAddresses) valid(schema int) bool {
	if schema == 3 {
		_, _, ok := InvitePair(a.UDP, a.PeerUDP)
		return ok && a.TCP == "" && a.PeerTCP == ""
	}
	if a.UDP != "" || a.PeerUDP != "" {
		return false
	}
	if schema == 1 {
		return a.PeerTCP == "" && InviteEndpoint(a.TCP)
	}
	_, _, ok := InvitePair(a.TCP, a.PeerTCP)
	return schema == 2 && ok
}

// Each new invitation has a fresh public ID, also used as its grant epoch.
// The secret itself is not persisted by the issuer.
type Invite struct {
	InviteAddresses
	ID, Issuer, Peer, Secret string
	Expires                  int64
}

func (i Invite) Code() string {
	q := url.Values{
		"dir": {"peer-to-issuer-status"}, "id": {i.ID}, "issuer": {i.Issuer}, "peer": {i.Peer},
		"exp": {strconv.FormatInt(i.Expires, 10)}, "secret": {i.Secret},
	}
	if i.UDP != "" {
		q.Set("udp", i.UDP)
		q.Set("peer_udp", i.PeerUDP)
		return quicInvitePrefix + q.Encode()
	}
	q.Set("tcp", i.TCP)
	if i.PeerTCP != "" {
		q.Set("peer_tcp", i.PeerTCP)
		return tcpInvitePrefix + q.Encode()
	}
	return invitePrefix + q.Encode()
}

func validID(id string) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == 16 && hex.EncodeToString(b) == id
}

func (i Invite) live(now time.Time) bool {
	return i.Expires > now.Unix() && i.Expires <= now.Add(inviteLife).Unix()
}

func ParseInvite(code, peer string, now time.Time) (Invite, error) {
	return parseInvite(code, peer, now, invitePrefix, 1)
}

func ParseTCPInvite(code, peer string, now time.Time) (Invite, error) {
	return parseInvite(code, peer, now, tcpInvitePrefix, 2)
}

func ParseQUICInvite(code, peer string, now time.Time) (Invite, error) {
	return parseInvite(code, peer, now, quicInvitePrefix, 3)
}

func parseInvite(code, peer string, now time.Time, prefix string, schema int) (Invite, error) {
	raw, ok := strings.CutPrefix(code, prefix)
	if !ok || len(code) > 1024 {
		return Invite{}, ErrInvite
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return Invite{}, ErrInvite
	}
	exp, err := strconv.ParseInt(q.Get("exp"), 10, 64)
	i := Invite{ID: q.Get("id"), Issuer: q.Get("issuer"), Peer: peer,
		InviteAddresses: InviteAddresses{TCP: q.Get("tcp"), PeerTCP: q.Get("peer_tcp"),
			UDP: q.Get("udp"), PeerUDP: q.Get("peer_udp")}, Secret: q.Get("secret"), Expires: exp}
	// Canonical round-trip rejects duplicates, omitted/unknown fields, a
	// different recipient or direction, fragments and alternative encodings.
	if err != nil || !i.live(now) || !validID(i.ID) || !ValidFingerprint(i.Issuer) ||
		!ValidFingerprint(peer) || i.Issuer == peer || !i.valid(schema) ||
		!ValidSecret(i.Secret) || i.Code() != code {
		return Invite{}, ErrInvite
	}
	return i, nil
}

// Grant is private to this instance. Never convert it to a legacy Host.
type Grant struct {
	ID string `json:"id"`
	InviteAddresses
	Token string `json:"token"`
}

type issued struct {
	Grant
	Expires int64  `json:"expires"`
	Proof   string `json:"proof"`
}

type pairingState struct {
	Schema     int               `json:"schema"`
	NodeID     string            `json:"node_id"`
	Generation string            `json:"generation"`
	Inbound    map[string]issued `json:"inbound"`
	Outbound   map[string]Grant  `json:"outbound"`
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (v pairingState) valid(id string, schema int) bool {
	if v.Schema != schema || v.NodeID != id || !ValidFingerprint(v.Generation) ||
		v.Inbound == nil || v.Outbound == nil || len(v.Inbound) > maxPeers || len(v.Outbound) > maxPeers {
		return false
	}
	valid := func(peer string, g Grant) bool {
		return peer != id && ValidFingerprint(peer) && validID(g.ID) && g.valid(schema)
	}
	for peer, r := range v.Inbound {
		if !valid(peer, r.Grant) || !ValidFingerprint(r.Proof) || r.Expires <= 0 ||
			r.Token != "" && !ValidSecret(r.Token) {
			return false
		}
	}
	for peer, g := range v.Outbound {
		if !valid(peer, g) || !ValidSecret(g.Token) {
			return false
		}
	}
	return true
}

// Store.mu serializes updates, but two cached copies could each redeem the
// same invitation. Allow only one live snapshot under the instance lock.
type pairingSlot struct {
	active *Pairings
	closed bool
}

func (slot *pairingSlot) close(s *Store) {
	s.mu.Lock()
	defer s.mu.Unlock()
	*slot = pairingSlot{closed: true}
}

// Pairings shares Store.mu with reset_token. Only the listening node opens it
// under the instance lock. Standalone stdio snapshots never read this file.
type Pairings struct {
	store *Store
	state pairingState
	file  string
	now   func() time.Time
}

func (s *Store) OpenPairings() (*Pairings, error) {
	return s.openPairings(pairingFile, 1)
}

// The explicit pair never imports loopback-only grants, or vice versa.
func (s *Store) OpenTCPPairings() (*Pairings, error) {
	return s.openPairings(tcpPairingFile, 2)
}

func (s *Store) OpenQUICPairings() (*Pairings, error) {
	return s.openPairings(quicPairingFile, 3)
}

func (s *Store) openPairings(file string, schema int) (*Pairings, error) {
	if _, limited := s.fs.(ports.LANOnly); limited || ports.StatusOnly(s.fs) {
		return nil, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock == nil || s.pairings.closed || s.pairings.active != nil {
		return nil, ErrInvalid
	}
	v := pairingState{Schema: schema, NodeID: s.settings.NodeID, Generation: digest(s.settings.Token),
		Inbound: map[string]issued{}, Outbound: map[string]Grant{}}
	data, err := s.read(file)
	if err == nil {
		var disk pairingState
		if json.Unmarshal(data, &disk) != nil || !disk.valid(s.settings.NodeID, schema) {
			return nil, ErrInvalid
		}
		// A private, versioned snapshot has a single encoding. Fail closed on
		// duplicate members, trailing input or a schema we don't understand.
		if !disk.matches(data) {
			return nil, ErrInvalid
		}
		v = disk
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, ErrInvalid
	}
	s.pairings.active = &Pairings{store: s, file: file, state: v, now: time.Now}
	return s.pairings.active, nil
}

func (v pairingState) matches(data []byte) bool {
	canonical, err := json.MarshalIndent(v, "", "  ")
	return err == nil && bytes.Equal(data, append(canonical, '\n'))
}

// Active lets a caller reject new remote work before sending a credential.
// Every read and commit still checks ownership under the same lock.
func (p *Pairings) Active() bool {
	p.store.mu.RLock()
	defer p.store.mu.RUnlock()
	return p.store.pairings.active == p
}

func (p *Pairings) Close() {
	p.store.mu.Lock()
	defer p.store.mu.Unlock()
	if p.store.pairings.active == p {
		p.store.pairings.active = nil
	}
}

// An issuer reset, including one performed in a legacy build, invalidates
// every inbound epoch without a second write to the configuration file.
func (p *Pairings) current() pairingState {
	v := p.state
	if generation := digest(p.store.settings.Token); generation != v.Generation {
		v.Generation = generation
		v.Inbound = map[string]issued{}
	}
	return v
}

// Preserve the filesystem cause for local diagnostics without exposing paths.
type pairingWriteError struct{ cause error }

func (e pairingWriteError) Error() string { return "ERR_OUTCOME_UNKNOWN" }
func (e pairingWriteError) Unwrap() error { return e.cause }

// Call with store.mu held. Report success only after the synced replacement.
func (p *Pairings) commit(v pairingState) error {
	if p.store.pairings.active != p || !v.valid(p.store.settings.NodeID, p.state.Schema) {
		return ErrInvalid
	}
	if err := p.store.save(p.file, v); err != nil {
		// Rename can succeed before directory sync fails. Reconcile the
		// visible snapshot under the lock, without claiming durability.
		data, readErr := p.store.read(p.file)
		switch {
		case readErr == nil && v.matches(data):
			p.state = v
		case readErr == nil && p.state.matches(data):
			return ErrInvalid
		default:
			// No verified snapshot. Require a fresh open before any access.
			p.store.pairings.active = nil
		}
		return pairingWriteError{err}
	}
	p.state = v
	return nil
}

// Issue rotates just peer -> this node, superseding even an unused card.
func (p *Pairings) Issue(peer, tcp string) (Invite, error) {
	return p.IssueAt(peer, InviteAddresses{TCP: tcp})
}

func (p *Pairings) IssueAt(peer string, addr InviteAddresses) (Invite, error) {
	p.store.mu.Lock()
	defer p.store.mu.Unlock()
	v := p.current()
	if !ValidFingerprint(peer) || peer == v.NodeID || !addr.valid(v.Schema) {
		return Invite{}, ErrInvalid
	}
	now := p.now()
	v.Inbound = maps.Clone(v.Inbound)
	for key, r := range v.Inbound {
		if r.Token == "" && r.Expires <= now.Unix() {
			delete(v.Inbound, key)
		}
	}
	var id [16]byte
	rand.Read(id[:])
	i := Invite{ID: hex.EncodeToString(id[:]), Issuer: v.NodeID, Peer: peer, InviteAddresses: addr,
		Secret: Secret(), Expires: now.Add(inviteLife).Unix()}
	v.Inbound[peer] = issued{Grant: Grant{ID: i.ID, InviteAddresses: addr}, Expires: i.Expires, Proof: digest(i.Secret)}
	if err := p.commit(v); err != nil {
		return Invite{}, err
	}
	return i, nil
}

// Exchange requires a verified TLS peer. Receipt lookup cannot consume a
// pending invitation or extend its lifetime. Redeeming twice is always an error.
func (p *Pairings) Exchange(i Invite, receipt bool) (Grant, error) {
	return p.ExchangeBefore(context.Background(), time.Time{}, i, receipt)
}

// ExchangeBefore also enforces the foreground round's cutoff under the
// store lock, after any wait for a previous snapshot or revocation.
func (p *Pairings) ExchangeBefore(ctx context.Context, until time.Time, i Invite, receipt bool) (Grant, error) {
	p.store.mu.Lock()
	defer p.store.mu.Unlock()
	v := p.current()
	r, ok := v.Inbound[i.Peer]
	if p.store.pairings.active != p || !ok || i.Issuer != v.NodeID || r.ID != i.ID || r.InviteAddresses != i.InviteAddresses ||
		r.Expires != i.Expires || !i.live(p.now()) || !ValidSecret(i.Secret) ||
		subtle.ConstantTimeCompare([]byte(r.Proof), []byte(digest(i.Secret))) != 1 ||
		receipt != (r.Token != "") {
		return Grant{}, ErrInvite
	}
	if ctx.Err() != nil || !until.IsZero() && !time.Now().Before(until) {
		return Grant{}, ErrInvite
	}
	if receipt {
		return r.Grant, nil
	}
	r.Token = Secret()
	v.Inbound = maps.Clone(v.Inbound)
	v.Inbound[i.Peer] = r
	if err := p.commit(v); err != nil {
		return Grant{}, err
	}
	return r.Grant, nil
}

func (p *Pairings) Accepts(peer string, g Grant) bool {
	p.store.mu.RLock()
	defer p.store.mu.RUnlock()
	r, ok := p.current().Inbound[peer]
	return p.store.pairings.active == p && ok && r.ID == g.ID && r.InviteAddresses == g.InviteAddresses && r.Token != "" &&
		subtle.ConstantTimeCompare([]byte(r.Token), []byte(g.Token)) == 1
}

func (p *Pairings) Outbound(issuer string) (Grant, bool) {
	p.store.mu.RLock()
	defer p.store.mu.RUnlock()
	if p.store.pairings.active != p {
		return Grant{}, false
	}
	g, ok := p.state.Outbound[issuer]
	return g, ok
}

func (p *Pairings) Remember(issuer string, g Grant) error {
	p.store.mu.Lock()
	defer p.store.mu.Unlock()
	v := p.current()
	v.Outbound = maps.Clone(v.Outbound)
	v.Outbound[issuer] = g
	return p.commit(v)
}

func (p *Pairings) Remove(peer string, inbound bool) error {
	p.store.mu.Lock()
	defer p.store.mu.Unlock()
	v := p.current()
	if inbound {
		v.Inbound = maps.Clone(v.Inbound)
		delete(v.Inbound, peer)
	} else {
		v.Outbound = maps.Clone(v.Outbound)
		delete(v.Outbound, peer)
	}
	return p.commit(v)
}
