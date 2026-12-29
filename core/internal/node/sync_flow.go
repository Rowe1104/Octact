package node

import (
	"context"
	"io"
	"sync"
	"time"
)

// All transfers to one identity share one budget (including opposite
// directions). Only data waiters queue. Control never acquires a permit.
type flowBudget struct {
	mu                   sync.Mutex
	rate                 int               // payload bytes/sec
	capacity             [trafficCount]int // smoothed delivered bytes/sec by direction
	window, active, good int
	floor                time.Duration
	quietUntil           time.Time
	queue                []*flowWaiter
	last                 string
	notify               chan struct{}
}
type flowWaiter struct{ session string }
type permit struct {
	flow  traffic
	width int
	rate  int
	start time.Time
}

const minRate = 64 << 10
const maxRate = 128 << 20

func (g *flowBudget) signal() {
	if g.notify != nil {
		close(g.notify)
	}
	g.notify = make(chan struct{})
}
func (g *flowBudget) init() {
	if g.rate != 0 {
		return
	}
	g.window = 1
	g.rate = 192 << 10
	g.signal()
}
func (g *flowBudget) backoff(now time.Time) {
	g.good = 0
	if now.Before(g.quietUntil) {
		return
	}
	g.rate = max(minRate, g.rate*2/3)
	g.window = max(1, g.window/2)
	g.quietUntil = now.Add(max(180*time.Millisecond, 2*g.floor))
}
func (g *flowBudget) control(elapsed time.Duration, failed bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.init()
	if failed || elapsed > max(300*time.Millisecond, 3*g.floor) {
		g.backoff(time.Now())
	} else if elapsed > 0 && (g.floor == 0 || elapsed < g.floor) {
		g.floor = elapsed
		if elapsed < 10*time.Millisecond && g.active == 0 && g.quietUntil.IsZero() {
			g.rate = 32 << 20
		}
	}
	g.signal()
}
func (g *flowBudget) first() *flowWaiter {
	for _, q := range g.queue {
		if q.session != g.last {
			return q
		}
	}
	return g.queue[0]
}
func (g *flowBudget) acquire(ctx context.Context, id string, flow traffic) (permit, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.init()
	w := &flowWaiter{id}
	g.queue = append(g.queue, w)
	defer func() {
		for i, v := range g.queue {
			if v == w {
				g.queue = append(g.queue[:i], g.queue[i+1:]...)
				break
			}
		}
		g.signal()
	}()
	for ctx.Err() == nil {
		width, rate := g.limits(flow)
		if g.active < width && g.first() == w {
			g.active++
			g.last = id
			return permit{flow: flow, width: width, rate: rate / width, start: time.Now()}, nil
		}
		changed := g.notify
		g.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-changed:
		}
		g.mu.Lock()
	}
	return permit{}, ctx.Err()
}

// A clean LAN must not train a later upload to burst at LAN speed on
// an asymmetric tunnel. Keep the control loop near the observed delivery
// rate even after thousands of successes. Allow one extra block to cover
// disk and protocol overhead beyond the estimated bandwidth-delay product.
func (g *flowBudget) limits(flow traffic) (int, int) {
	width, rate := g.window, g.rate
	if goodput := g.capacity[flow]; goodput > 0 {
		rate = min(rate, max(minRate, goodput*6))
		if flow == upload && g.floor >= 15*time.Millisecond {
			bdp := int(time.Duration(goodput) * min(g.floor, 250*time.Millisecond) / time.Second)
			width = min(width, max(2, 1+(bdp+pieceSize/2)/pieceSize))
		}
	}
	return width, rate
}

func (g *flowBudget) release(p permit, n int, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.active--
	now := time.Now()
	elapsed := now.Sub(p.start)
	if ok && n >= pieceSize/2 && elapsed > 0 {
		delivered := min(maxRate, int(int64(n*p.width)*int64(time.Second)/int64(elapsed)))
		prev := g.capacity[p.flow]
		if prev == 0 {
			prev = delivered
		}
		g.capacity[p.flow] = (7*prev + delivered) / 8
		// Limit stored credit too: a latency event must reduce the actual
		// send rate instead of only reducing an unreachable ceiling.
		_, g.rate = g.limits(p.flow)
	}
	// Subtract deliberate pacing. Compare the remaining queuing delay
	// with the best authenticated control round-trip, not the file size.
	queue := now.Sub(p.start) - time.Duration(int64(max(0, n-8192))*int64(time.Second)/int64(p.rate))
	if !ok || queue > max(320*time.Millisecond, 4*g.floor) {
		g.backoff(now)
	} else if now.After(g.quietUntil) {
		g.good++
		if g.good >= 2*p.width {
			g.good = 0
			step := max(8192, g.rate/8)
			// Probe more quickly only on the first clean ramp. A congestion
			// event switches this identity to gradual additive recovery.
			if g.quietUntil.IsZero() && g.rate < 1<<20 && queue < max(120*time.Millisecond, 2*g.floor) {
				step = g.rate / 2
			}
			g.rate = min(maxRate, g.rate+step)
			if g.window < 4 && (n <= 8192 || g.rate >= g.window*(384<<10)) && queue < max(120*time.Millisecond, 2*g.floor) {
				g.window++
			}
		}
	}
	g.signal()
}

// Bounded bursts prevent a whole block from sitting ahead of a command
// on a low-rate tunnel. Never accumulate credit while a socket is stalled.
type pacedReader struct {
	ctx  context.Context
	src  io.Reader
	rate int
	next time.Time
}

func (r *pacedReader) Read(buf []byte) (int, error) {
	if r.rate <= 0 || r.rate >= 16<<20 {
		return r.src.Read(buf)
	}
	if d := time.Until(r.next); d > 0 {
		timer := time.NewTimer(d)
		select {
		case <-r.ctx.Done():
			timer.Stop()
			return 0, r.ctx.Err()
		case <-timer.C:
		}
	}
	n, err := r.src.Read(buf[:min(len(buf), 8192)])
	r.next = time.Now().Add(time.Duration(int64(n) * int64(time.Second) / int64(r.rate)))
	return n, err
}
