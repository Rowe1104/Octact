package ipc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"sync"

	"octact/core/ports"
)

// Registration is supplied by the instance manager, never by a wire message.
// SessionDone must close on logout, lock, process loss or graphical login on
// a registered server. Probe must complete a separate stop handshake.
type Registration struct {
	Credentials        ports.IndicatorCreds
	Verifier           ports.NativeIndicatorVerifier
	SessionDone        <-chan struct{}
	AdminHeadless      bool
	NoGraphicalSession func() bool
	Probe              func(context.Context) error
	// Emergency must synchronously latch pause without waiting for I/O.
	Emergency func()
}

// Gate is one-shot. Only a fresh registration after local review can resume.
type Gate struct {
	mu                              sync.Mutex
	reg                             Registration
	salt                            [32]byte
	used, paused, allowed, entering bool
	subscription                    *Channel
	generation                      uint64
	wait                            chan struct{}
	stopped                         chan struct{}
}

func NewGate(r Registration) (*Gate, error) {
	c := r.Credentials
	valid := r.SessionDone != nil && r.Emergency != nil && r.Probe != nil && ports.ValidInstanceID(c.Instance) && c.Generation > 0
	if r.AdminHeadless {
		valid = valid && r.Verifier == nil && c.LaunchNonce == "" && r.NoGraphicalSession != nil && r.NoGraphicalSession()
	} else {
		valid = valid && r.Verifier != nil && ValidNonce(c.LaunchNonce) && c.ExpectedBinary != "" && c.PID > 0
	}
	if !valid {
		if r.Emergency != nil {
			r.Emergency()
		}
		return nil, ErrAuth
	}
	g := &Gate{reg: r, generation: c.Generation, stopped: make(chan struct{})}
	rand.Read(g.salt[:])
	go func() {
		select {
		case <-r.SessionDone:
			g.Pause()
		case <-g.stopped:
		}
	}()
	return g, nil
}
func (g *Gate) authenticate(instance string, p ports.PeerIdentity, nonce string) bool {
	g.mu.Lock()
	c := g.reg.Credentials
	if g.paused || g.reg.AdminHeadless || g.used || c.Instance != instance || p.PID != c.PID || p.SessionID != c.SessionID || subtle.ConstantTimeCompare([]byte(nonce), []byte(c.LaunchNonce)) != 1 {
		g.mu.Unlock()
		return false
	}
	g.used = true
	g.reg.Credentials.LaunchNonce = ""
	g.mu.Unlock()
	return g.reg.Verifier.VerifyIndicatorPeer(p, c) == nil
}

func (g *Gate) subscribe(ch *Channel) error {
	g.mu.Lock()
	if !g.used || g.paused || g.subscription != nil {
		g.mu.Unlock()
		return ErrAuth
	}
	g.subscription = ch
	n := g.generation
	g.mu.Unlock()
	return ch.notice(n, NoticeIdle, "", "")
}

func (ch *Channel) notice(n uint64, state NoticeState, source, method string) error {
	return ch.Send(Object{"op": "notice", "generation": n, "state": state, "source": source, "method": method})
}
func (g *Gate) visible(n uint64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.paused || g.wait == nil || n != g.generation {
		return false
	}
	close(g.wait)
	g.wait = nil
	return true
}

// Enter requires a new visible acknowledgement for each controlled interval.
// The indicator receives only a registration-scoped pseudonym.
func (g *Gate) Enter(ctx context.Context, alias, method string) error {
	g.mu.Lock()
	if g.entering || g.allowed || g.paused {
		g.mu.Unlock()
		return ErrPaused
	}
	g.entering = true
	ch := g.subscription
	g.mu.Unlock()
	fail := func() error { g.Pause(); return ErrPaused }
	if !ValidTarget(alias) || method != "" && !ValidTarget(method) || !g.reg.AdminHeadless && ch == nil {
		return fail()
	}
	ctx, cancel := context.WithTimeout(ctx, DefaultVisibleTimeout)
	defer cancel()
	timeout := context.AfterFunc(ctx, g.Pause)
	defer timeout()
	if g.reg.Probe(ctx) != nil {
		return fail()
	}
	if g.reg.AdminHeadless {
		if !g.reg.NoGraphicalSession() {
			return fail()
		}
	} else {
		g.mu.Lock()
		if g.paused || g.generation == ^uint64(0) {
			g.mu.Unlock()
			return fail()
		}
		g.generation++
		n := g.generation
		ack := make(chan struct{})
		g.wait = ack
		g.mu.Unlock()
		digest := sha256.Sum256(append(g.salt[:], alias...))
		source := "peer_" + hex.EncodeToString(digest[:8])
		if ch.notice(n, NoticeControlled, source, method) != nil {
			return fail()
		}
		select {
		case <-ack:
		case <-ctx.Done():
			return fail()
		case <-g.stopped:
			return ErrPaused
		}
	}
	g.mu.Lock()
	if !timeout() || g.paused || ctx.Err() != nil || !g.live() {
		g.mu.Unlock()
		return fail()
	}
	g.allowed = true
	g.entering = false
	g.mu.Unlock()
	return nil
}

func (g *Gate) live() bool {
	select {
	case <-g.reg.SessionDone:
		return false
	default:
	}
	return g.reg.AdminHeadless || g.subscription != nil && g.subscription.m.ctx.Err() == nil
}
func (g *Gate) Allowed() bool {
	g.mu.Lock()
	ok := g.allowed && g.live()
	lost := g.allowed && !ok
	g.mu.Unlock()
	if ok && g.reg.AdminHeadless && !g.reg.NoGraphicalSession() {
		g.Pause()
		return false
	}
	if lost {
		g.Pause()
	}
	return ok
}

func (g *Gate) Idle() error {
	g.mu.Lock()
	if !g.allowed {
		g.mu.Unlock()
		return ErrPaused
	}
	g.allowed = false
	g.entering = true
	ch, n := g.subscription, g.generation
	g.mu.Unlock()
	if ch != nil && ch.notice(n, NoticeIdle, "", "") != nil {
		g.Pause()
		return ErrPaused
	}
	g.mu.Lock()
	g.entering = false
	g.mu.Unlock()
	return nil
}

func (g *Gate) Pause() {
	g.mu.Lock()
	if g.paused {
		g.mu.Unlock()
		return
	}
	g.paused = true
	g.allowed = false
	close(g.stopped)
	ch, n := g.subscription, g.generation
	g.mu.Unlock()
	g.reg.Emergency()
	// A lost or backpressured indicator must never hold up stop.
	if ch != nil && ch.m.ctx.Err() == nil {
		go func() { _ = ch.notice(n, NoticePaused, "", "") }()
	}
}

func (g *Gate) Ready() bool {
	g.mu.Lock()
	ok := !g.paused && g.live()
	g.mu.Unlock()
	return ok && (!g.reg.AdminHeadless || g.reg.NoGraphicalSession())
}
