package node

import (
	"context"
	"time"

	"octact/core/internal/config"
	"octact/core/ports"
)

func (e *Engine) networkPort() ports.Network { n, _ := e.native.(ports.Network); return n }

func (e *Engine) watchNetwork(ctx context.Context) {
	n := e.networkPort()
	if n == nil {
		return
	}
	events := make(chan struct{}, 1)
	go func() {
		_ = n.WatchNetwork(ctx, func() {
			e.routeEpoch.Add(1) // Invalidate pending observations before debounce.
			select {
			case events <- struct{}{}:
			default:
			}
		})
	}()
	go coalesce(ctx, events, 350*time.Millisecond, func() {
		if ctx.Err() != nil {
			return
		}
		e.mu.Lock()
		var hosts []config.Host
		for _, pc := range e.cache {
			if len(hosts) == 2 {
				break
			}
			hosts = append(hosts, pc.host)
		}
		e.mu.Unlock()
		e.networkChanged()
		if !e.reprobing.CompareAndSwap(false, true) {
			return
		}
		go func() {
			defer e.reprobing.Store(false)
			trial, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			for _, h := range hosts {
				if trial.Err() != nil {
					return
				}
				if current, ok := e.store.Find(h.NodeID); ok && current == h {
					_, _, _ = e.remoteStatus(trial, h)
				}
			}
		}()
	})
}

func coalesce(ctx context.Context, events <-chan struct{}, delay time.Duration, change func()) {
	var timer *time.Timer
	var tick <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-events:
			if !ok {
				return
			}
			if timer == nil {
				timer = time.NewTimer(delay)
			} else {
				timer.Reset(delay)
			}
			tick = timer.C
		case <-tick:
			tick = nil
			change()
		}
	}
}

func (e *Engine) networkChanged() {
	e.routeEpoch.Add(1)
	e.generation.Add(1)
	e.clearPeerPools()
	if e.mesh != nil {
		e.mesh.RefreshIdle(config.Host{})
	}
}
