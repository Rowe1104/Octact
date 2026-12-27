package transport

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/url"
	"slices"
	"strings"
	"time"

	"octact/core/internal/identity"
	p "octact/core/internal/protocol"
)

type invitation struct {
	temporary bool
	digest    [32]byte
	scopes    []string
	until     time.Time
	shown     bool
	hide      context.CancelFunc
}
type tombstone struct {
	code   p.Code
	forget time.Time
}
type attempt struct {
	at     time.Time
	ip, fp string
}

func (n *Node) sweep() {
	now := n.now()
	for k, t := range n.history {
		if !now.Before(t.forget) {
			delete(n.history, k)
		}
	}
	if n.invite != nil && !now.Before(n.invite.until) {
		n.burn(expired)
	}
	if a := n.pending; a != nil && (!now.Before(a.Expires) || a.ctx.Err() != nil) {
		n.finish(a, expired)
	}
}

func (n *Node) burn(code p.Code) {
	if i := n.invite; i != nil {
		i.hide()
		n.history[i.digest] = tombstone{code, i.until.Add(5 * time.Minute)}
		n.invite = nil
	}
}
func (n *Node) invalidate() {
	n.burn(used)
	if a := n.pending; a != nil {
		n.finish(a, auth)
	}
}

// Withdraw closes the invitation and any pending approval, never refunding a code.
func (n *Node) Withdraw() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.invalidate()
}

func (n *Node) Invite(ctx context.Context, eps, scopes []string) error {
	return n.issue(ctx, eps, scopes, false)
}
func (n *Node) InviteGuest(ctx context.Context, eps []string) error {
	return n.issue(ctx, eps, []string{"readonly"}, true)
}
func (n *Node) issue(ctx context.Context, eps, scopes []string, temporary bool) error {
	if len(eps) < 1 || len(eps) > 4 || !validScopes(scopes) {
		return p.ErrParams
	}
	q := url.Values{"v": {"1"}, "fp": {n.store.Fingerprint()}, "scopes": {strings.Join(scopes, ",")}}
	for _, ep := range eps {
		addr, err := endpoint(ep)
		if err != nil {
			return err
		}
		q.Add("ep", addr.String())
	}
	n.mu.Lock()
	n.sweep()
	if n.pending != nil || n.invite != nil && !n.invite.shown || len(n.history) >= 4096 {
		n.mu.Unlock()
		return busy
	}
	if !n.allowed("invite", identity.Peer{Scopes: scopes}) {
		n.mu.Unlock()
		return auth
	}
	n.burn(used)
	tok := randomID()
	start := n.now()
	show, cancel := context.WithTimeout(ctx, 5*time.Second)
	i := &invitation{temporary: temporary, hide: cancel, digest: sha256.Sum256([]byte(tok)), scopes: slices.Clone(scopes), until: start.Add(300 * time.Second)}
	n.invite = i
	n.mu.Unlock()
	q.Set("tok", tok)
	defer cancel()
	err := n.gate.Reveal(show, "octact://pair?"+q.Encode())
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.invite != i {
		return auth
	}
	if err != nil || show.Err() != nil || n.now().Sub(start) >= 5*time.Second {
		n.burn(used)
		return auth
	}
	i.shown = true
	return nil
}

func parseInvite(uri string) (identity.Peer, string, error) {
	var r identity.Peer
	const prefix = "octact://pair?"
	if !strings.HasPrefix(uri, prefix) || len(uri) > 2048 || strings.ContainsAny(uri, "#+ \r\n\t") {
		return r, "", auth
	}
	q := url.Values{}
	for item := range strings.SplitSeq(uri[len(prefix):], "&") {
		k, v, ok := strings.Cut(item, "=")
		k, e1 := url.PathUnescape(k)
		v, e2 := url.PathUnescape(v)
		if !ok || e1 != nil || e2 != nil || v == "" || k != "ep" && q.Has(k) {
			return r, "", auth
		}
		switch k {
		case "fp", "ep", "v", "tok", "scopes":
		default:
			return r, "", auth
		}
		q.Add(k, v)
	}
	r.Scopes = strings.Split(q.Get("scopes"), ",")
	if q.Get("v") != "1" || len(q["ep"]) < 1 || len(q["ep"]) > 4 || !validScopes(r.Scopes) {
		return r, "", auth
	}
	for _, k := range []string{"tok", "fp"} {
		v := q.Get(k)
		b, err := base64.RawURLEncoding.Strict().DecodeString(v)
		if err != nil || len(b) != 32 || len(v) != 43 {
			return r, "", auth
		}
	}
	for _, v := range q["ep"] {
		a, err := endpoint(v)
		if err != nil {
			return r, "", auth
		}
		r.Endpoints = append(r.Endpoints, a.String())
	}
	r.FP = q.Get("fp")
	return r, q.Get("tok"), nil
}

// Charge pairing attempts only once the ClientHello selects pairing,
// before server certificate exchange. Earlier admission uses slots.
// The same entry is charged to the certificate once it has been verified.
func (n *Node) reserve(ctx context.Context, ip string) (*attempt, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if ctx.Err() != nil {
		return nil, auth
	}
	n.sweep()
	if n.invite == nil || !n.invite.shown {
		return nil, auth
	}
	now := n.now()
	n.attempts = slices.DeleteFunc(n.attempts, func(a *attempt) bool { return now.Sub(a.at) >= time.Minute })
	count := 0
	for _, a := range n.attempts {
		if a.ip == ip {
			count++
		}
	}
	if len(n.attempts) >= 30 || count >= 5 {
		return nil, limited
	}
	a := &attempt{at: now, ip: ip}
	n.attempts = append(n.attempts, a)
	return a, nil
}

func (n *Node) charge(ctx context.Context, a *attempt, fp string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if ctx.Err() != nil {
		return auth
	}
	n.sweep()
	if n.invite == nil || !n.invite.shown {
		return auth
	}
	count := 0
	a.fp = fp
	for _, v := range n.attempts {
		if v.fp == fp {
			count++
		}
	}
	if count > 5 || !slices.Contains(n.attempts, a) {
		return limited
	}
	return nil
}

type Pending struct {
	ID, FP, Name, OS string
	Scopes           []string
	Epoch            uint64
	Expires          time.Time
}

type approval struct {
	temporary bool
	Pending
	ctx    context.Context
	result chan error
}

// Offering is false after a consumed invitation loses its approval channel.
func (n *Node) Offering() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sweep()
	return n.invite != nil || n.pending != nil
}

func (n *Node) Pending() (Pending, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sweep()
	if n.pending == nil {
		return Pending{}, false
	}
	a := n.pending.Pending
	a.Scopes = slices.Clone(a.Scopes)
	return a, true
}

func (n *Node) consume(ctx context.Context, fp string, payload p.Object, deadline time.Time) (*approval, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sweep()
	digest := sha256.Sum256([]byte(payload["tok"].(string)))
	i := n.invite
	if i == nil || !i.shown || subtle.ConstantTimeCompare(i.digest[:], digest[:]) != 1 {
		if t, ok := n.history[digest]; ok {
			return nil, t.code
		}
		return nil, auth
	}
	n.burn(used)
	if _, ok := n.in.Peers[fp]; !i.temporary && ok || n.tempIn != nil || i.temporary && !ok && len(n.in.Peers) >= 64 || fp == n.store.Fingerprint() || ctx.Err() != nil {
		return nil, auth
	}
	if deadline.After(i.until) {
		deadline = i.until
	}
	if !n.now().Before(deadline) {
		return nil, timeout
	}
	a := &approval{temporary: i.temporary, Pending: Pending{randomID(), fp, payload["client_name"].(string), payload["client_os"].(string), i.scopes, n.epoch, deadline}, ctx: ctx, result: make(chan error, 1)}
	n.pending = a
	return a, nil
}

func (n *Node) finish(a *approval, err error) {
	if n.pending == a {
		n.pending = nil
		a.result <- err
	}
}

// Decide is local only. Closing the approval surface calls Decide with
// approve=false. IndependentFP must come from the out-of-band comparison.
func (n *Node) Decide(view Pending, independentFP string, approve bool) error {
	n.commit.Lock()
	defer n.commit.Unlock()
	n.mu.Lock()
	defer n.mu.Unlock()
	a := n.pending
	if a == nil || view.ID != a.ID {
		return auth
	}
	r := identity.Peer{FP: a.FP, Name: a.Name, Scopes: a.Scopes}
	var err error
	switch {
	case !n.now().Before(a.Expires):
		err = expired
	case !approve || a.ctx.Err() != nil || a.Epoch != n.epoch || view.Epoch != a.Epoch || independentFP != a.FP || view.FP != a.FP ||
		view.Name != a.Name || view.OS != a.OS || !slices.Equal(view.Scopes, a.Scopes) || !n.allowed("approve", r):
		err = auth
	case a.temporary:
		if n.tempIn != nil || !slices.Equal(a.Scopes, []string{"readonly"}) {
			err = auth
			break
		}
		r.Generation = temporaryGeneration()
		n.tempIn = &r
	default:
		err = n.persist(true, a.FP, r, func() bool {
			return n.pending == a && a.ctx.Err() == nil && n.now().Before(a.Expires) && n.allowed("approve", r)
		})
	}
	n.finish(a, err)
	return err
}

func InvitePin(uri string) (string, error) { peer, _, err := parseInvite(uri); return peer.FP, err }
