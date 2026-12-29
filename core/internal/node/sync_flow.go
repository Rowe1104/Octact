package node

import (
	"bytes"
	"context"
	"sync"
	"time"
)

// All transfers to one identity share one budget (including opposite
// directions). Only data waiters queue. Control never acquires a permit.
type flowBudget struct {
	mu       sync.Mutex
	paths    [3]flowPath
	reserved int
	queue    []*flowWaiter
	last     string
	notify   chan struct{}
}

// Reserve 1/width of a single peer budget per permit. Integer twelfths
// represent all window sizes (1..4) exactly, even across window changes.
const budgetUnits = 12
const flowIdle = 30 * time.Second

type flowPath struct {
	generation uint64
	floor      time.Duration
	sampled    time.Time
	directions [trafficCount]flowDirection
}

type flowDirection struct {
	rate, capacity       int
	window, active, good int
	quietUntil, last     time.Time
	single               time.Duration
}
type flowWaiter struct{ session string }
type permit struct {
	generation uint64
	path       peerPath
	flow       traffic
	width      int
	rate       int
	start      time.Time
}

const minRate = 64 << 10
const maxRate = 128 << 20

func (g *flowBudget) signal() {
	if g.notify != nil {
		close(g.notify)
	}
	g.notify = make(chan struct{})
}

func (p *flowPath) baseline(now time.Time) time.Duration {
	if now.Sub(p.sampled) >= flowIdle && p.directions[upload].active == 0 && p.directions[download].active == 0 {
		p.floor = 0
	}
	return p.floor
}

func (p *flowPath) direction(flow traffic, now time.Time) *flowDirection {
	d := &p.directions[flow]
	if d.rate == 0 || d.active == 0 && now.Sub(d.last) >= flowIdle {
		*d = flowDirection{window: 1, rate: 192 << 10, last: now}
		if floor := p.baseline(now); floor > 0 && floor < 10*time.Millisecond {
			d.rate = 32 << 20
		}
	}
	return d
}

func (d *flowDirection) backoff(now time.Time, floor time.Duration) {
	d.good = 0
	d.single = 0
	if now.Before(d.quietUntil) {
		return
	}
	d.rate = max(minRate, d.rate*2/3)
	d.window = max(1, d.window/2)
	d.quietUntil = now.Add(max(180*time.Millisecond, 2*floor))
}

// A promoted connection has its own authenticated status sample. Old
// permits still release shared credit, but cannot train its replacement.
func (g *flowBudget) promoted(elapsed time.Duration, replace bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p := &g.paths[direct]
	if replace {
		*p = flowPath{generation: p.generation + 1}
	}
	if elapsed > 0 && elapsed <= 300*time.Millisecond {
		p.floor = elapsed
		p.sampled = time.Now()
	}
	g.signal()
}

func (g *flowBudget) control(path peerPath, elapsed time.Duration, failed bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	p := &g.paths[path]
	floor := p.baseline(now)
	if failed || elapsed > max(300*time.Millisecond, 3*floor) {
		for i := range p.directions {
			d := &p.directions[i]
			if d.active > 0 {
				d.backoff(now, floor)
			}
		}
	} else if elapsed > 0 {
		if floor == 0 || elapsed < floor {
			p.floor = elapsed
		}
		p.sampled = now
	}
	g.signal()
}

func (pc *peerClient) acquirePiece(ctx context.Context, id string, flow traffic) (permit, error) {
	paths := pc.order(flow, time.Now())
	if len(paths) == 0 {
		return permit{}, errOffline
	}
	return pc.budget.acquire(ctx, id, flow, paths[0])
}

func (g *flowBudget) first() *flowWaiter {
	for _, q := range g.queue {
		if q.session != g.last {
			return q
		}
	}
	return g.queue[0]
}

func (g *flowBudget) acquire(ctx context.Context, id string, flow traffic, path peerPath) (permit, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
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
		now := time.Now()
		p := &g.paths[path]
		if g.first() == w {
			d := p.direction(flow, now)
			width, rate := d.limits(flow, p.baseline(now))
			if g.reserved+budgetUnits/width <= budgetUnits {
				d.active++
				g.reserved += budgetUnits / width
				g.last = id
				return permit{generation: p.generation, path: path, flow: flow, width: width, rate: rate / width, start: time.Now()}, nil
			}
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
func (g *flowDirection) limits(flow traffic, floor time.Duration) (int, int) {
	width, rate := g.window, g.rate
	if goodput := g.capacity; goodput > 0 {
		rate = min(rate, max(minRate, goodput*6))
		if flow == upload && (floor == 0 || floor >= 15*time.Millisecond) {
			bdp := int(time.Duration(goodput) * min(floor, 250*time.Millisecond) / time.Second)
			width = min(width, max(2, 1+(bdp+pieceSize/2)/pieceSize))
		}
	}
	return width, rate
}

func (b *flowBudget) release(p permit, path peerPath, n int, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	defer b.signal()
	b.reserved -= budgetUnits / p.width
	route := &b.paths[p.path]
	if p.generation != route.generation {
		return
	}
	g := &route.directions[p.flow]
	g.active--
	now := time.Now()
	g.last = now
	route.sampled = now
	floor := route.floor
	// A fallback after admission used a different path and pacing estimate.
	if path != p.path {
		g.backoff(now, floor)
		return
	}
	elapsed := now.Sub(p.start)
	if ok && n >= pieceSize/2 && elapsed > 0 {
		delivered := min(maxRate, int(int64(n*p.width)*int64(time.Second)/int64(elapsed)))
		prev := g.capacity
		if prev == 0 {
			prev = delivered
		}
		g.capacity = (7*prev + delivered) / 8
		// Limit stored credit too: a latency event must reduce the actual
		// send rate instead of only reducing an unreachable ceiling.
		_, g.rate = g.limits(p.flow, floor)
	}
	// Subtract deliberate pacing. Compare the remaining queuing delay
	// with the best authenticated control round-trip, not the file size.
	queue := elapsed
	if p.rate < 16<<20 {
		queue -= time.Duration(int64(max(0, n-8192)) * int64(time.Second) / int64(p.rate))
	}
	if !ok || queue > max(320*time.Millisecond, 4*floor) {
		g.backoff(now, floor)
	} else if now.After(g.quietUntil) {
		// With only one block outstanding, its own serialization and ACK
		// can exceed the growth threshold even on an empty link. Track the
		// best single-block service time for growth only. Never discount it
		// from the congestion tests above or from control probes.
		growthDelay := queue
		if p.width == 1 && n == pieceSize && queue > 0 {
			if g.single == 0 || queue < g.single {
				g.single = queue
			}
			growthDelay -= max(0, g.single-floor)
		}
		clean := growthDelay < max(120*time.Millisecond, 2*floor)
		// When pacing dominates a clean block, the measured rate is a
		// lower bound. Probe once per full window until the observed
		// delivery is no longer limited by our own pacing. After backoff
		// keep the slower recovery until a clean interval has elapsed.
		ramp := clean && queue < max(120*time.Millisecond, 2*floor) && g.quietUntil.IsZero() &&
			g.capacity > 0 && g.rate < 3*g.capacity
		g.good++
		if g.good >= 2*p.width || ramp && g.good >= p.width {
			g.good = 0
			step := max(8192, g.rate/8)
			if ramp {
				step = g.rate
			} else if clean && (g.quietUntil.IsZero() || now.Sub(g.quietUntil) >= 2*time.Second) && g.rate < 1<<20 {
				step = g.rate / 2
			}
			g.rate = min(maxRate, g.rate+step)
			if g.window < 4 && (n <= 8192 || g.rate >= g.window*(384<<10)) && clean {
				g.window++
			}
		}
	}
}

// Bounded bursts prevent a whole block from sitting ahead of a command
// on a low-rate tunnel. Never accumulate credit while a socket is stalled.
type pacedReader struct {
	ctx  context.Context
	src  *bytes.Reader
	rate int
	next time.Time
}

func (r *pacedReader) Read(buf []byte) (int, error) {
	// io.Copy may probe for EOF. No additional bytes need pacing then.
	if r.src.Len() == 0 || r.rate <= 0 || r.rate >= 16<<20 {
		return r.src.Read(buf)
	}
	previous := r.next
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
	interval := time.Duration(int64(n) * int64(time.Second) / int64(r.rate))
	now := time.Now()
	// Compensate scheduler jitter, never banking more than half a tick.
	r.next = now.Add(interval)
	if !previous.IsZero() {
		r.next = r.next.Add(-min(interval/2, max(0, now.Sub(previous))))
	}
	return n, err
}
