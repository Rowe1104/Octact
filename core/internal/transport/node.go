// Package transport implements private, authenticated links. It never starts
// listeners, provides business methods or supplies local policy decisions.
package transport

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"sync"
	"time"

	"octact/core/internal/identity"
	p "octact/core/internal/protocol"
)

const (
	auth        p.Code = "ERR_AUTH_FAILED"
	revoked     p.Code = "ERR_AUTH_REVOKED"
	denied      p.Code = "ERR_TARGET_DENIED"
	busy        p.Code = "ERR_BUSY"
	expired     p.Code = "ERR_PAIR_EXPIRED"
	used        p.Code = "ERR_PAIR_USED"
	limited     p.Code = "ERR_RATE_LIMIT"
	timeout     p.Code = "ERR_TIMEOUT"
	canceled    p.Code = "ERR_CANCELLED"
	unreachable p.Code = "ERR_NODE_UNREACHABLE"
	storage     p.Code = "ERR_IO"
)

var namePattern = regexp.MustCompile("^[a-z][a-z0-9-]{0,47}$")

// Gate belongs to the local authenticated administrator and policy layer.
// Allow must be a nonblocking check of the current immutable snapshot. For
// outbound it checks both caller ACL and explicitly enabled alias + pin + persistent generation.
// An epoch change invalidates all decisions taken under the old policy.
type Gate interface {
	Allow(action, name, fp string, scopes []string, epoch, generation uint64) bool
	// Reveal must use a private, exclusive local channel and wait for shown.
	Reveal(context.Context, string) error
	// Confirm must independently obtain the full B pin from the local user.
	Confirm(context.Context, string) (string, error)
}

type Node struct {
	store    *identity.Store
	gate     Gate
	name     string
	now      func() time.Time
	mu       sync.Mutex
	epoch    uint64
	in, out  identity.Book
	active   map[*lease]bool
	invite   *invitation
	pending  *approval
	history  map[[32]byte]tombstone
	attempts []*attempt
	// Only package tests install synthetic capabilities and a handler.
	methods []string
	handle  handler
}

func New(s *identity.Store, g Gate, name string, now func() time.Time) (*Node, error) {
	if s == nil || g == nil || !namePattern.MatchString(name) || now == nil {
		return nil, auth
	}
	in, err := s.Load(true)
	if err != nil {
		return nil, storage
	}
	out, err := s.Load(false)
	if err != nil {
		return nil, storage
	}
	return &Node{store: s, gate: g, name: name, now: now, in: in, out: out, active: map[*lease]bool{}, history: map[[32]byte]tombstone{}, methods: p.Capabilities()}, nil
}

// Activate is called by the local owner only, after policy validation.
// Stop precedes pause, shutdown, disable or policy replacement.
func (n *Node) Activate(epoch uint64) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if epoch == 0 || n.epoch != 0 || !n.gate.Allow("activate", n.name, n.store.Fingerprint(), nil, epoch, 0) {
		return auth
	}
	n.epoch = epoch
	return nil
}
func (n *Node) Stop() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.stop()
}
func (n *Node) stop() {
	n.epoch = 0
	n.invalidate()
	for l := range n.active {
		l.cancel()
	}
}

func randomID() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func validScopes(scopes []string) bool {
	if !slices.Contains(scopes, "readonly") || slices.Contains(scopes, "gui.input") && !slices.Contains(scopes, "gui.inspect") {
		return false
	}
	for i, s := range scopes {
		if slices.Contains(scopes[:i], s) {
			return false
		}
		switch s {
		case "readonly", "exec", "sync", "gui.input", "gui.inspect", "tunnel":
		default:
			return false
		}
	}
	return true
}

func endpoint(v string) (netip.AddrPort, error) {
	a, err := netip.ParseAddrPort(v)
	ip := a.Addr().Unmap()
	if err != nil || a.Port() == 0 || a.Addr().Zone() != "" || !(ip.IsLoopback() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip)) {
		return netip.AddrPort{}, auth
	}
	return netip.AddrPortFrom(ip, a.Port()), nil
}

func (n *Node) allowed(action string, r identity.Peer) bool {
	return n.epoch != 0 && n.gate.Allow(action, r.Name, r.FP, slices.Clone(r.Scopes), n.epoch, r.Generation)
}

func (n *Node) book(in bool) *identity.Book {
	if in {
		return &n.in
	}
	return &n.out
}

// Serialized copy-on-write. A failed durable write locks the instance.
func (n *Node) persist(in bool, key string, r identity.Peer) error {
	b := n.book(in)
	next := identity.Book{Revision: b.Revision + 1, Peers: maps.Clone(b.Peers)}
	if next.Revision == 0 {
		return p.ErrLimit
	}
	if r.FP == "" {
		delete(next.Peers, key)
	} else {
		if _, exists := b.Peers[key]; exists || len(b.Peers) >= 64 {
			return auth
		}
		for _, v := range b.Peers {
			if v.FP == r.FP {
				return auth
			}
		}
		r.Generation = next.Revision
		next.Peers[key] = r
	}
	if n.store.Save(in, next) != nil {
		n.stop()
		return storage
	}
	*b = next
	return nil
}

// Revoke uses an inbound fingerprint. Forget uses a local outbound alias.
// The gate owner must also remove the alias + pin from outbound_targets.
func (n *Node) Revoke(fp string) error    { return n.remove(true, fp) }
func (n *Node) Forget(alias string) error { return n.remove(false, alias) }
func (n *Node) remove(in bool, key string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	r, ok := n.book(in).Peers[key]
	op := "forget"
	if in {
		op = "revoke"
	}
	if !ok || !n.gate.Allow(op, r.Name, r.FP, slices.Clone(r.Scopes), n.epoch, r.Generation) {
		return auth
	}
	for l := range n.active {
		if l.in == in && l.peer.FP == r.FP {
			l.cancel()
		}
	}
	return n.persist(in, key, identity.Peer{})
}

type lease struct {
	n        *Node
	in, pair bool
	peer     identity.Peer
	ctx      context.Context
	cancel   context.CancelFunc
}

func (n *Node) acquire(ctx context.Context, in, pair bool, r identity.Peer) (*lease, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	l := &lease{n, in, pair, r, ctx, cancel}
	if !l.validLocked() {
		cancel()
		return nil, auth
	}
	n.active[l] = true
	return l, nil
}
func (l *lease) release() {
	l.cancel()
	l.n.mu.Lock()
	delete(l.n.active, l)
	l.n.mu.Unlock()
}
func (l *lease) valid() bool {
	l.n.mu.Lock()
	defer l.n.mu.Unlock()
	return l.validLocked()
}
func (l *lease) validLocked() bool {
	if l.ctx.Err() != nil {
		return false
	}
	n := l.n
	if l.pair {
		return n.allowed("pair", l.peer)
	}
	key, op := l.peer.Name, "outbound"
	if l.in {
		key, op = l.peer.FP, "inbound"
	}
	r, ok := n.book(l.in).Peers[key]
	return ok && r.Generation == l.peer.Generation && r.FP == l.peer.FP && n.allowed(op, r)
}
