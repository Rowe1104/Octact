package transport

import (
	"context"
	"errors"
	"io"
	"net"
	"time"

	"github.com/hashicorp/yamux"
	"octact/core/internal/identity"
	p "octact/core/internal/protocol"
)

// PairProgress lives on the outgoing pairing goroutine, never on the wire.
// Its snapshot contains no peer-controlled fields, raw error or credential.
type PairProgress struct {
	started, changed, dialUntil time.Time
	phase, category             string
	dials, handshakes           int
	submitted, silent           bool
}

type progressKey struct{}

func TrackPair(ctx context.Context) (context.Context, *PairProgress) {
	now := time.Now()
	t := &PairProgress{started: now, changed: now, phase: "admission"}
	return context.WithValue(ctx, progressKey{}, t), t
}
func PairJoining(ctx context.Context) { pairProgress(ctx).stage("route") }
func pairProgress(ctx context.Context) *PairProgress {
	t, _ := ctx.Value(progressKey{}).(*PairProgress)
	return t
}
func (t *PairProgress) stage(phase string) {
	if t != nil {
		t.phase, t.changed, t.category = phase, time.Now(), ""
	}
}
func (t *PairProgress) Activating() { t.stage("activate") }
func (t *PairProgress) Failure(err error) p.Object {
	kind := t.category
	if kind == "" {
		switch {
		case errors.Is(err, context.Canceled), errors.Is(err, canceled):
			kind = "cancelled"
		case timedOut(err):
			kind = "timeout"
		case errors.Is(err, unreachable):
			kind = "unreachable"
		case errors.Is(err, p.ErrStream):
			kind = "interrupted"
		case errors.Is(err, auth), errors.Is(err, denied), errors.Is(err, revoked), errors.Is(err, expired), errors.Is(err, used), errors.Is(err, limited):
			kind = "denied"
		default:
			kind = "unavailable"
		}
	}
	now := time.Now()
	return p.Object{"phase": t.phase, "category": kind, "elapsed_ms": int(now.Sub(t.started).Milliseconds()), "phase_ms": int(now.Sub(t.changed).Milliseconds()), "dials": t.dials, "handshakes": t.handshakes, "submitted": t.submitted}
}
func timedOut(err error) bool {
	var e net.Error
	return errors.Is(err, yamux.ErrConnectionWriteTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, timeout) || errors.As(err, &e) && e.Timeout()
}

// Only classify locally observed I/O deadlines as timeouts. In particular
// neither EOF nor a TLS alert proves that the network timed out.
func pairIO(ctx context.Context, err error) error {
	t := pairProgress(ctx)
	if t == nil || err == auth || err == revoked || err == denied {
		return auth
	}
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return canceled
	case timedOut(err) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		return timeout
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.ErrShortWrite), errors.Is(err, net.ErrClosed), errors.Is(err, yamux.ErrSessionShutdown), errors.Is(err, yamux.ErrConnectionReset):
		t.category = "interrupted"
	}
	return auth
}

type handshakeReader struct {
	net.Conn
	received bool
}

func (r *handshakeReader) Read(b []byte) (int, error) {
	n, e := r.Conn.Read(b)
	if n != 0 {
		r.received = true
	}
	return n, e
}

// Only the first silent local TLS deadline is recoverable. Dial count and
// wall-clock budget are shared across both attempts. Never retry a frame.
func (n *Node) dialPair(ctx context.Context, r identity.Peer) (*link, error) {
	t := pairProgress(ctx)
	if t == nil || !r.Overlay {
		return n.dial(ctx, r, true)
	}
	t.dialUntil = time.Now().Add(pairDialBudget)
	l, e := n.dial(ctx, r, true)
	if e != timeout || !t.silent || t.handshakes != 1 || t.submitted || t.dials >= maxPairDials || ctx.Err() != nil || !time.Now().Before(t.dialUntil) {
		return l, e
	}
	n.mu.Lock()
	allowed := ctx.Err() == nil && n.allowed("pair", r)
	n.mu.Unlock()
	if !allowed {
		t.stage("admission")
		return nil, auth
	}
	t.silent = false
	return n.dial(ctx, r, true)
}

const pairDialBudget = 8 * time.Second
const maxPairDials = 3
