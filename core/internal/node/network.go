package node

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/protocol"
	"octact/core/internal/transport"
	"octact/core/ports"
)

func (e *Engine) lanDialer() *transport.PeerDialer {
	return &transport.PeerDialer{LANDial: func(ctx context.Context, addr string) (net.Conn, error) {
		return e.lan.DialLAN(ctx, e.addr, addr)
	}}
}

func (e *Engine) networkPort() ports.Network {
	if e.lan != nil || NativeOnly {
		return nil
	}
	n, _ := e.native.(ports.Network)
	return n
}

// A LAN pairing is committed only after the pinned peer returns its status.
// Keep the trial outside the pool so a bad refresh cannot displace a valid
// connection or leave credentials for an unregistered peer in the cache.
func (e *Engine) pairLAN(ctx context.Context, source string, data json.RawMessage) (result, error) {
	var a struct {
		Code  string `json:"code"`
		Alias string `json:"alias"`
	}
	if err := decodeStrict(data, &a); err != nil || a.Code == "" || a.Alias != "" && !config.Label(a.Alias) {
		return nil, protocol.ErrParams
	}
	h, err := config.Parse(a.Code)
	if err != nil || h.NodeID == e.store.Settings().NodeID {
		return nil, config.ErrInvalid
	}
	if _, err := netip.ParseAddrPort(h.LANAddr); err != nil {
		return nil, config.ErrInvalid
	}
	h.MeshName, h.MeshSecret, h.MeshIP = "", "", ""
	pc := e.newPeerClient(h)
	defer pc.closeIdle()
	start := time.Now()
	_, _, err = pc.probeStatus(ctx, start.Add(transport.StatusProbeTimeout), false)
	code := ""
	if err != nil {
		code = err.Error()
	}
	e.log.Record(audit.DirectionOutbound, source, h.NodeID, "host_status", time.Since(start), code)
	if err != nil {
		return nil, err
	}
	h, err = e.store.AddManual(h, a.Alias)
	if err != nil {
		return nil, config.ErrInvalid
	}
	e.evictPeer(h.NodeID)
	return result{"node_id": h.NodeID, "alias": h.Alias, "lan_addr": h.LANAddr, "lan_only": true}, nil
}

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
