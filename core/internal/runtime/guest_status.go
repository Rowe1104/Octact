package runtime

import (
	"context"
	"encoding/json"
	"octact/core/internal/policy"
	p "octact/core/internal/protocol"
	"octact/core/internal/transport"
	"sync"
	"sync/atomic"
	"time"
)

// One in-flight, payload-free read per temporary grant. Each CLI/workbench
// caller still passes its own policy and audit gates. Never cache a response.
type statusGroup struct {
	mu                          sync.Mutex
	current                     *statusRead
	merged, firstRPC, handshake atomic.Int64
}
type statusRead struct {
	done      chan struct{}
	result    []byte
	abandoned bool
	err       error
}

func (g *statusGroup) read(ctx, grant context.Context, call func() (object, error)) (object, error) {
	for {
		if grant.Err() != nil {
			return nil, policy.ErrRevoked
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		g.mu.Lock()
		f := g.current
		if f == nil {
			f = &statusRead{done: make(chan struct{})}
			g.current = f
			g.mu.Unlock()
			out, err := call()
			f.err = err
			f.abandoned = ctx.Err() != nil
			if err == nil && !f.abandoned {
				f.result, f.err = json.Marshal(out)
			}
			g.mu.Lock()
			g.current = nil
			close(f.done)
			g.mu.Unlock()
		} else {
			g.merged.Add(1)
			g.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-grant.Done():
				return nil, policy.ErrRevoked
			case <-f.done:
			}
		}
		if grant.Err() != nil {
			return nil, policy.ErrRevoked
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// A cancelled leader owns only its own RPC. A still-authorized waiter
		// can issue its own read with its own deadline and fresh remote id.
		if f.abandoned {
			continue
		}
		if f.err != nil {
			return nil, f.err
		}
		// Parse separately: callers must not share nested maps, slices or RPC ids.
		return p.ParseObject(f.result)
	}
}

func (d *daemon) crossInfo(ctx context.Context, v *snapshot) object {
	if v == nil || v.ctx.Err() != nil || d.paused() {
		return nil
	}
	var m transport.Overlay
	var shown, decision, review, pair, handshake, rpc, merged int64
	inbound := v.sharing != nil
	if inbound {
		m = v.sharing.mesh
		if t := v.sharing.timing; t != nil {
			shown, decision = t.shown.Load(), t.decision.Load()
		}
	} else if g := v.guest; g != nil {
		m = g.mesh
		review = g.reviewMS
		pair = g.pairMS
		handshake = g.status.handshake.Load()
		rpc = g.status.firstRPC.Load()
		merged = g.status.merged.Load()
	}
	if m == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	st := m.Diagnostics(ctx)
	if d.view.Load() != v || v.ctx.Err() != nil || d.paused() {
		return nil
	}
	if !d.node.GuestConnected(inbound) || ctx.Err() != nil {
		st.Path = "unknown"
	}
	return object{
		"path":             st.Path,
		"pair_dial_ms":     int(st.PairDial),
		"pair_tries":       int(st.PairTries),
		"pair_tls_ms":      int(st.PairTLS),
		"pair_frame_ms":    int(st.PairFrame),
		"pair_reply_ms":    int(st.PairReply),
		"pair_eof_ms":      int(st.PairEOF),
		"business_dial_ms": int(st.BusinessDial),
		"business_tries":   int(st.BusinessTries),
		"business_tls_ms":  int(st.BusinessTLS),
		"hello_ms":         int(st.Hello),
		"stun_requests":    int(st.STUNRequests),
		"stun_responses":   int(st.STUNResponses),
		"stun_expired":     int(st.STUNExpired),
		"punch_controls":   int(st.Controls),
		"direct_sockets":   int(st.Direct),
		"punch_writes":     int(st.PunchWrites),
		"udp_blocked":      int(st.Blocked),
		"shown_ms":         int(shown),
		"decision_ms":      int(decision),
		"review_ms":        int(review), "warm_ms": int(st.Warm),
		"dns_ms": int(st.DNS), "load_ms": int(st.Load), "start_ms": int(st.Start),
		"bootstrap_ms": int(st.Bootstrap), "ready_ms": int(st.Ready), "resolved": int(st.Resolved),
		"stun_dns": int(st.STUNDNS), "stun_answers": int(st.STUNAnswers),
		"nat_known": int(st.NATKnown), "candidates": int(st.Candidates),
		"pair_ms": int(pair), "handshake_ms": int(handshake),
		"first_rpc_ms": int(rpc), "merged": int(merged),
	}
}

// Only the authenticated local inspect command reads this bounded record.
// Never attach it to node.status, the audit stream or the peer response.
type pairFailure struct {
	until time.Time
	info  object
}

func (d *daemon) rememberPair(info object) {
	const ttl = 90 * time.Second
	f := &pairFailure{time.Now().Add(ttl), info}
	d.lastPair.Store(f)
	time.AfterFunc(ttl, func() { d.lastPair.CompareAndSwap(f, nil) })
}
