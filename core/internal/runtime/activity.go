package runtime

import (
	"context"
	"sync"

	"octact/core/internal/identity"
	"octact/core/internal/ipc"
	"octact/core/internal/latch"
)

// A visible acknowledgement covers one continuous interval for one peer.
// A second peer cannot hide the displayed source while handles are live.
type controlledInterval struct {
	mu                 sync.Mutex
	gate               *ipc.Gate
	fp, source, method string
	count              int
	changing           bool
}

func (c *controlledInterval) enter(ctx context.Context, g *ipc.Gate, peer identity.Peer, method string) (context.Context, func(), error) {
	c.mu.Lock()
	if c.changing || c.count > 0 && (c.fp != peer.FP || c.gate != g || !g.Allowed()) {
		c.mu.Unlock()
		return ctx, nil, syncBusy
	}
	if c.count == 0 {
		c.changing = true
		c.mu.Unlock()
		e := g.Enter(ctx, peer.Name, method)
		c.mu.Lock()
		c.changing = false
		if e != nil {
			c.mu.Unlock()
			return ctx, nil, e
		}
		c.gate, c.fp = g, peer.FP
		c.source, c.method = peer.Name, method
	}
	c.count++
	c.mu.Unlock()
	hold := func() func() { c.mu.Lock(); c.count++; c.mu.Unlock(); return c.leave }
	return latch.WithActivity(ctx, hold), c.leave, nil
}
func (c *controlledInterval) leave() {
	c.mu.Lock()
	c.count--
	if c.count != 0 {
		c.mu.Unlock()
		return
	}
	g := c.gate
	c.changing = true
	c.mu.Unlock()
	if g.Idle() != nil {
		g.Pause()
	}
	c.mu.Lock()
	c.changing = false
	c.gate = nil
	c.fp = ""
	c.mu.Unlock()
}
