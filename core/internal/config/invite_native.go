//go:build octact_native

package config

import (
	"bytes"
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
	invitePrefix = "octact://invite?v=1&"
	inviteLife   = 5 * time.Minute
	pairingFile  = "pairings-v1.json"
	maxPeers     = 256
)

var ErrInvite = errors.New("ERR_AUTH")

// This slice only accepts explicit loopback listeners, never an advertised
// address obtained from a wildcard bind. The exact TCP port is part of the grant.
func InviteEndpoint(addr string) bool {
	ap, err := netip.ParseAddrPort(addr)
	return err == nil && ap.Port() != 0 && ap.String() == addr && ap.Addr().IsLoopback() &&
		!ap.Addr().Is4In6() && ap.Addr().Zone() == ""
}

// Each new invitation has a fresh public ID, also used as its grant epoch.
// The secret itself is not persisted by the issuer.
type Invite struct {
	ID, Issuer, Peer, TCP, Secret string
	Expires                       int64
}

func (i Invite) Code() string {
	return invitePrefix + url.Values{
		"dir": {"peer-to-issuer-status"}, "id": {i.ID}, "issuer": {i.Issuer}, "peer": {i.Peer},
		"tcp": {i.TCP}, "exp": {strconv.FormatInt(i.Expires, 10)}, "secret": {i.Secret},
	}.Encode()
}

func validID(id string) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == 16 && hex.EncodeToString(b) == id
}

func (i Invite) live(now time.Time) bool {
	return i.Expires > now.Unix() && i.Expires <= now.Add(inviteLife).Unix()
}

func ParseInvite(code, peer string, now time.Time) (Invite, error) {
	raw, ok := strings.CutPrefix(code, invitePrefix)
	if !ok || len(code) > 1024 {
		return Invite{}, ErrInvite
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return Invite{}, ErrInvite
	}
	exp, err := strconv.ParseInt(q.Get("exp"), 10, 64)
	i := Invite{ID: q.Get("id"), Issuer: q.Get("issuer"), Peer: peer,
		TCP: q.Get("tcp"), Secret: q.Get("secret"), Expires: exp}
	// Canonical round-trip rejects duplicates, omitted/unknown fields, a
	// different recipient or direction, fragments and alternative encodings.
	if err != nil || !i.live(now) || !validID(i.ID) || !ValidFingerprint(i.Issuer) ||
		!ValidFingerprint(peer) || i.Issuer == peer || !InviteEndpoint(i.TCP) ||
		!ValidSecret(i.Secret) || i.Code() != code {
		return Invite{}, ErrInvite
	}
	return i, nil
}

// Grant is private to this instance. Never convert it to a legacy Host.
type Grant struct {
	ID    string `json:"id"`
	TCP   string `json:"tcp"`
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

func (v pairingState) valid(id string) bool {
	if v.Schema != 1 || v.NodeID != id || !ValidFingerprint(v.Generation) ||
		v.Inbound == nil || v.Outbound == nil || len(v.Inbound) > maxPeers || len(v.Outbound) > maxPeers {
		return false
	}
	valid := func(peer string, g Grant) bool {
		return peer != id && ValidFingerprint(peer) && validID(g.ID) && InviteEndpoint(g.TCP)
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
	now   func() time.Time
}

func (s *Store) OpenPairings() (*Pairings, error) {
	if _, limited := s.fs.(ports.LANOnly); limited || ports.StatusOnly(s.fs) {
		return nil, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock == nil || s.pairings.closed || s.pairings.active != nil {
		return nil, ErrInvalid
	}
	v := pairingState{Schema: 1, NodeID: s.settings.NodeID, Generation: digest(s.settings.Token),
		Inbound: map[string]issued{}, Outbound: map[string]Grant{}}
	data, err := s.read(pairingFile)
	if err == nil {
		var disk pairingState
		if json.Unmarshal(data, &disk) != nil || !disk.valid(s.settings.NodeID) {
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
	s.pairings.active = &Pairings{store: s, state: v, now: time.Now}
	return s.pairings.active, nil
}

func (v pairingState) matches(data []byte) bool {
	canonical, err := json.MarshalIndent(v, "", "  ")
	return err == nil && bytes.Equal(data, append(canonical, '\n'))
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
	if p.store.pairings.active != p || !v.valid(p.store.settings.NodeID) {
		return ErrInvalid
	}
	if err := p.store.save(pairingFile, v); err != nil {
		// Rename can succeed before directory sync fails. Reconcile the
		// visible snapshot under the lock, without claiming durability.
		data, readErr := p.store.read(pairingFile)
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
	p.store.mu.Lock()
	defer p.store.mu.Unlock()
	v := p.current()
	if !ValidFingerprint(peer) || peer == v.NodeID || !InviteEndpoint(tcp) {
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
	i := Invite{ID: hex.EncodeToString(id[:]), Issuer: v.NodeID, Peer: peer, TCP: tcp,
		Secret: Secret(), Expires: now.Add(inviteLife).Unix()}
	v.Inbound[peer] = issued{Grant: Grant{ID: i.ID, TCP: tcp}, Expires: i.Expires, Proof: digest(i.Secret)}
	if err := p.commit(v); err != nil {
		return Invite{}, err
	}
	return i, nil
}

// Exchange requires a verified TLS peer. Receipt lookup cannot consume a
// pending invitation or extend its lifetime. Redeeming twice is always an error.
func (p *Pairings) Exchange(i Invite, receipt bool) (Grant, error) {
	p.store.mu.Lock()
	defer p.store.mu.Unlock()
	v := p.current()
	r, ok := v.Inbound[i.Peer]
	if p.store.pairings.active != p || !ok || i.Issuer != v.NodeID || r.ID != i.ID || r.TCP != i.TCP ||
		r.Expires != i.Expires || !i.live(p.now()) || !ValidSecret(i.Secret) ||
		subtle.ConstantTimeCompare([]byte(r.Proof), []byte(digest(i.Secret))) != 1 ||
		receipt != (r.Token != "") {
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
	return p.store.pairings.active == p && ok && r.ID == g.ID && r.TCP == g.TCP && r.Token != "" &&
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
