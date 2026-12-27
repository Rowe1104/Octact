package runtime

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"time"

	"octact/core/internal/cli"
	"octact/core/internal/ipc"
	"octact/core/internal/policy"
	p "octact/core/internal/protocol"
	"octact/core/internal/providers/syncprov"
	"octact/core/ports"
)

type Client struct {
	// ExistingOnly prevents a disconnected desktop from silently launching a background daemon.
	ExistingOnly bool
	instance
	role    ipc.Role
	mu      sync.Mutex
	shared  *ipc.Mux
	closed  bool
	guiMu   sync.Mutex
	handles map[string]clientWindow
}

func NewClient(c Config, mcp bool) (*Client, error) {
	i, e := configure(c)
	if e != nil {
		return nil, e
	}
	role := ipc.RoleCLI
	if mcp {
		role = ipc.RoleMCP
	}
	return &Client{instance: i, role: role, handles: map[string]clientWindow{}}, nil
}
func (c *Client) Close() error {
	c.mu.Lock()
	c.closed = true
	m := c.shared
	c.mu.Unlock()
	if m != nil {
		m.Close()
	}
	c.guiMu.Lock()
	clear(c.handles)
	c.guiMu.Unlock()
	return nil
}
func (c *Client) release(m *ipc.Mux) {
	if c.role != ipc.RoleMCP {
		m.Close()
	}
}
func (c *Client) connect(ctx context.Context, ep ports.IPCEndpoint, display func(context.Context, []byte) error) (*ipc.Mux, error) {
	if c.role == ipc.RoleMCP && ep != ports.EndpointAPI {
		return nil, auth
	}
	if c.role == ipc.RoleMCP {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.closed {
			return nil, unavailable
		}
		if c.shared != nil {
			return c.shared, nil
		}
	}
	conn, err := c.local.Dial(ctx, c.id, ep)
	if err != nil {
		if c.ExistingOnly || ep == ports.EndpointStop {
			return nil, unavailable
		}
		if err = c.ensure(ctx); err != nil {
			return nil, err
		}
		conn, err = c.local.Dial(ctx, c.id, ep)
		if err != nil {
			return nil, unavailable
		}
	}
	cfg := c.ipcConfig(ep, c.role)
	cfg.Display = display
	cfg.Invitations = new(ipc.Invitations)
	// Keep the connection alive long enough to send cancel on this channel.
	m, err := ipc.Open(context.WithoutCancel(ctx), conn, cfg)
	if err == nil && c.role == ipc.RoleMCP {
		c.shared = m
	}
	return m, err
}
func terminal(ctx context.Context, ch *ipc.Channel, onLine func(string) error) (p.Reply, error) {
	for {
		ev, e := ch.Receive(ctx)
		if e != nil {
			if ctx.Err() != nil {
				_ = ch.Send(object{"op": "cancel"})
				return p.Reply{}, ctx.Err()
			}
			return p.Reply{}, p.ErrStream
		}
		if ev.Terminal {
			result, err := extract(ev.Message)
			if err == nil && ev.Capture != nil {
				err = p.VerifyCapture(result, ev.Capture)
			}
			return p.Reply{Result: result, Capture: ev.Capture}, err
		}
		if ev.Message["op"] == "blob" || ev.End {
			continue
		}
		if onLine == nil {
			return p.Reply{}, p.ErrStream
		}
		if ev.Message["op"] == "stream" {
			if e = ch.End(); e != nil {
				return p.Reply{}, e
			}
			continue
		}

		line, e := p.DecodeLogLine(ev.Data)
		if e != nil {
			return p.Reply{}, e
		}
		if e = onLine(line); e != nil {
			_ = ch.Send(object{"op": "cancel"})
			return p.Reply{}, e
		}
	}
}
func (c *Client) Admin(ctx context.Context, r cli.AdminRequest) (p.Reply, error) {
	var display func(context.Context, []byte) error
	if r.OnReveal != nil {
		display = func(ctx context.Context, b []byte) error {
			// ipc.display emits the actual shown frame only on a successful callback.
			shown := false
			e := r.OnReveal(ctx, cli.RevealEvent{RequestID: r.RequestID, URI: b, Shown: func(ctx context.Context, id string) error {
				if id != r.RequestID || shown {
					return auth
				}
				shown = true
				return ctx.Err()
			}})
			if e != nil || !shown {
				return auth
			}
			return nil
		}
	}
	m, e := c.connect(ctx, ports.EndpointAdmin, display)
	if e != nil {
		return p.Reply{}, e
	}
	defer c.release(m)
	if r.Action != "" {
		r.Args["action"] = r.Action
	}
	ch, e := m.Call(object{"op": "admin", "verb": r.Verb, "args": r.Args, "request_id": r.RequestID})
	if e != nil {
		return p.Reply{}, e
	}
	return terminal(ctx, ch, nil)
}
func (c *Client) Pause(ctx context.Context, _ cli.PauseRequest) (p.Reply, error) {
	m, e := c.connect(ctx, ports.EndpointStop, nil)
	if e != nil {
		return p.Reply{}, e
	}
	defer c.release(m)
	return p.Reply{Result: okay()}, m.Pause(ctx)
}
func (c *Client) Hosts(ctx context.Context) ([]p.HostInfo, error) {
	m, e := c.connect(ctx, ports.EndpointAPI, nil)
	if e != nil {
		return nil, e
	}
	defer c.release(m)
	id, e := p.NewUUIDv7(time.Now)
	if e != nil {
		return nil, e
	}
	ch, e := m.Call(object{"op": "hosts", "id": id})
	if e != nil {
		return nil, e
	}
	r, e := terminal(ctx, ch, nil)
	if e != nil {
		return nil, e
	}
	var items []p.HostInfo
	b, _ := json.Marshal(r.Result["items"])
	e = json.Unmarshal(b, &items)
	return items, e
}
func (c *Client) Call(ctx context.Context, r p.Invocation) (p.Reply, error) {
	if c.role == ipc.RoleMCP && strings.HasPrefix(r.Method, "gui.") {
		return c.guiInvoke(ctx, r)
	}
	return c.invoke(ctx, r, nil, nil)
}
func (c *Client) LogFollow(ctx context.Context, r cli.LogFollowRequest, onLine func(string) error) (p.Reply, error) {
	return c.invoke(ctx, p.Invocation{Target: r.Target, Method: "log.tail", Payload: r.Payload, TimeoutMS: r.TimeoutMS}, nil, onLine)
}

type sink struct{ ch *ipc.Channel }

func (s sink) Write(b []byte) (int, error) {
	n := 0
	for len(b) > 0 {
		size := min(len(b), p.MaxChunk)
		if e := s.ch.Chunk(b[:size]); e != nil {
			return n, e
		}
		n += size
		b = b[size:]
	}
	return n, nil
}
func (s sink) End() error { return s.ch.End() }
func (c *Client) invoke(ctx context.Context, r p.Invocation, pack func(sink) error, onLine func(string) error) (p.Reply, error) {
	m, e := c.connect(ctx, ports.EndpointAPI, nil)
	if e != nil {
		return p.Reply{}, e
	}
	defer c.release(m)
	id, e := p.NewUUIDv7(time.Now)
	if e != nil {
		return p.Reply{}, e
	}
	params := object{"timeout_ms": r.TimeoutMS, "payload": r.Payload}
	if r.RequestID != "" {
		params["request_id"] = r.RequestID
		if e = c.note(r.RequestID); e != nil {
			return p.Reply{}, e
		}
	}
	rpc := object{"jsonrpc": "2.0", "id": id, "method": r.Method, "params": params}
	ch, e := m.Call(object{"op": "call", "target": r.Target, "rpc": rpc})
	if e != nil {
		return p.Reply{}, e
	}
	if pack != nil {
		e = ch.Send(object{"op": "blob", "bytes": r.Payload["bytes"], "sha256": r.Payload["sha256"]})
		if e == nil {
			e = pack(sink{ch})
		}
		if e != nil {
			if e == io.ErrClosedPipe {
				return terminal(ctx, ch, nil)
			}
			_ = ch.Send(object{"op": "cancel"})
			return p.Reply{}, e
		}
	}
	return terminal(ctx, ch, onLine)
}

func (c *Client) SyncApply(ctx context.Context, r p.Delta) (p.Reply, error) {
	manifest := func(host, root string) (syncprov.Manifest, error) {
		var out syncprov.Manifest
		response, e := c.Call(ctx, p.Invocation{Target: host, Method: "sync.manifest", TimeoutMS: r.TimeoutMS, Payload: object{"root": root}})
		if e != nil {
			return out, e
		}
		raw, _ := json.Marshal(response.Result)
		e = json.Unmarshal(raw, &out)
		return out, e
	}
	dst, e := manifest(r.Target, r.Root)
	if e != nil {
		return p.Reply{}, e
	}
	src, e := manifest("local", r.Source)
	if e != nil {
		return p.Reply{}, e
	}
	if src.Skipped != 0 {
		return p.Reply{}, p.Code("ERR_PATH_PROTECTED")
	}
	raw, e := c.readPolicy()
	if e != nil {
		return p.Reply{}, e
	}
	store := new(policy.Store)
	if e = store.Apply(raw); e != nil {
		return p.Reply{}, e
	}
	engine, e := syncprov.Source(c.Host, store, c.private)
	if e != nil {
		return p.Reply{}, e
	}
	defer engine.Close()
	t := syncprov.Ticket{Authority: policy.Authority{Generation: store.Inspect().Generation, Direction: policy.Local, LocalACL: []string{"readonly"}}}
	plan, e := engine.PlanDelta(ctx, t, r.Source, dst)
	if e != nil {
		return p.Reply{}, e
	}
	// Never upload a path or digest absent from the daemon-approved tree.
	approved := map[string]syncprov.Item{}
	for _, item := range src.Items {
		approved[item.Path] = item
	}
	for _, item := range plan.Changes {
		if approved[item.Path] != item {
			return p.Reply{}, syncprov.Busy
		}
	}
	if r.DryRun {
		return p.Reply{Result: object{"changes": plan.Changes, "revision": plan.Revision}}, nil
	}
	payload, e := asObject(plan, nil)
	if e != nil {
		return p.Reply{}, e
	}
	nonce, e := ipc.GenerateNonce()
	if e != nil {
		return p.Reply{}, e
	}
	payload["stream"] = nonce
	payload["root"] = r.Root
	return c.invoke(ctx, p.Invocation{Target: r.Target, Method: "sync.apply", TimeoutMS: r.TimeoutMS, RequestID: r.RequestID, Payload: payload}, func(w sink) error { return engine.PackDelta(ctx, t, r.Source, plan, w) }, nil)
}
