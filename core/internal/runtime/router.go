package runtime

import (
	"context"
	"io"
	"maps"
	"slices"
	"sync"
	"time"

	"octact/core/internal/ipc"
	"octact/core/internal/policy"
	p "octact/core/internal/protocol"
	"octact/core/internal/transport"
)

type route struct {
	mu      sync.Mutex
	session *transport.Session
	latency int64
	system  string
}
type pool struct {
	mu     sync.Mutex
	routes map[routeKey]*route
}

func (c *pool) get(alias routeKey) *route {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.routes == nil {
		c.routes = make(map[routeKey]*route)
	}
	if c.routes[alias] == nil {
		c.routes[alias] = new(route)
	}
	return c.routes[alias]
}
func (c *pool) clear() { c.mu.Lock(); c.routes = nil; c.mu.Unlock() }
func (c *pool) drop(alias string) {
	c.mu.Lock()
	for k := range c.routes {
		if k.alias == alias {
			delete(c.routes, k)
		}
	}
	c.mu.Unlock()
}
func (d *daemon) hosts(m *ipc.Mux) (object, error) {
	if d.paused() {
		return nil, policy.ErrPaused
	}
	v := d.view.Load()
	if v == nil {
		return nil, unavailable
	}
	items := []p.HostInfo{}
	for _, alias := range slices.Sorted(maps.Keys(v.pins)) {
		r := d.cache.get(routeKey{alias, m})
		r.mu.Lock()
		info := p.HostInfo{Alias: alias}
		if r.system != "" {
			online := r.session != nil && r.session.Active()
			system, ms := r.system, r.latency
			info.OS = &system
			info.LatencyMS = &ms
			info.Online = &online
		}
		r.mu.Unlock()
		items = append(items, info)
	}
	return object{"items": items}, nil
}
func (d *daemon) session(ctx context.Context, v *snapshot, alias string) (*transport.Session, error) {
	if _, ok := v.pins[alias]; !ok {
		return nil, policy.ErrTarget
	}
	key := routeKey{alias, owner(ctx)}
	r := d.cache.get(key)
	r.mu.Lock()
	defer r.mu.Unlock()
	if v.ctx.Err() != nil || ctx.Err() != nil {
		return nil, policy.ErrRevoked
	}
	if r.session != nil && r.session.Active() {
		return r.session, nil
	}
	start := time.Now()
	life, cancel := context.WithCancel(v.ctx)
	stop := context.AfterFunc(ctx, cancel)
	session, err := d.node.Connect(life, alias)
	if !stop() || err != nil {
		cancel()
		if err == nil {
			err = ctx.Err()
		}
		return nil, err
	}
	if key.m != nil {
		context.AfterFunc(key.m.Lifetime(), cancel)
	}
	d.workers.Go(func() { <-session.Done(); cancel() })
	r.session = session
	r.system = session.OS()
	r.latency = time.Since(start).Milliseconds()
	if g := v.guest; g != nil && g.peer.Name == alias {
		g.status.handshake.CompareAndSwap(0, max(int64(1), r.latency))
	}
	return session, nil
}

func shareableStatus(req object) bool {
	params, ok := req["params"].(object)
	payload, empty := params["payload"].(object)
	return req["method"] == "node.status" && ok && empty && len(payload) == 0 && params["request_id"] == nil
}

func (d *daemon) forward(ctx context.Context, v *snapshot, alias string, req object, s stream) (object, error) {
	if g := v.guest; g != nil && g.peer.Name == alias && shareableStatus(req) && owner(ctx) == nil {
		return g.status.read(ctx, v.ctx, func() (object, error) { return d.sendRemote(ctx, v, alias, req, s) })
	}
	return d.sendRemote(ctx, v, alias, req, s)
}

func (d *daemon) sendRemote(ctx context.Context, v *snapshot, alias string, req object, s stream) (object, error) {
	session, e := d.session(ctx, v, alias)
	if e != nil {
		return nil, e
	}
	// Local RPC ids never enter the shared pool. Cancellation belongs to
	// this call's context, never to a peer-selected identifier.
	outbound := maps.Clone(req)
	id, e := p.NewUUIDv7(time.Now)
	if e != nil {
		return nil, e
	}
	outbound["id"] = id
	if until, ok := ctx.Deadline(); ok {
		ms := time.Until(until).Milliseconds()
		if ms < 1 {
			return nil, context.DeadlineExceeded
		}
		params := maps.Clone(req["params"].(object))
		params["timeout_ms"] = ms
		outbound["params"] = params
	}
	var transfer func(context.Context, *transport.DataStream) error
	payload := req["params"].(object)["payload"].(object)
	if payload["stream"] != nil {
		transfer = func(ctx context.Context, data *transport.DataStream) error {
			for {
				var b []byte
				var e error
				if req["method"] == "sync.apply" {
					b, e = s.read(ctx)
				} else {
					b, e = data.Receive()
				}
				if e == io.EOF {
					return nil
				}
				if e != nil {
					return e
				}
				if req["method"] == "sync.apply" {
					e = data.Send(b)
				} else {
					e = s.write(b)
				}
				if e != nil {
					return e
				}
			}
		}
	}
	start := time.Now()
	response, e := session.Call(ctx, outbound, transfer)
	if g := v.guest; g != nil && g.peer.Name == alias && req["method"] == "node.status" && e == nil && response["error"] == nil {
		g.status.firstRPC.CompareAndSwap(0, max(int64(1), time.Since(start).Milliseconds()))
	}
	if e != nil {
		return nil, e
	}
	return extract(response)
}
