// Package tunnelprov manages loopback listeners and target-side TCP leases.
// It does not start a listener on construction or accept reverse forwarding.
package tunnelprov

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"octact/core/internal/latch"
	"octact/core/internal/policy"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

type Provider struct {
	mu            sync.Mutex
	routes        map[*tunnel]struct{}
	peer          func(*policy.Session) ports.TunnelPeer
	tcp           ports.TCP
	allowLoopback bool
	tunnels       latch.Leases[*tunnel]
}

// allowLoopback is a trusted installation decision. It must be false on
// shared hosts unless the administrator has explicitly opted in.
func New(tcp ports.TCP, allowLoopback bool, alarm func(string)) *Provider {
	return &Provider{tcp: tcp, allowLoopback: allowLoopback, routes: make(map[*tunnel]struct{}), tunnels: latch.Leases[*tunnel]{Max: 4, Idle: time.Minute, Lifetime: 30 * time.Minute, Alarm: alarm}}
}

// NewController resolves a trusted transport by the exact admitted session.
// A missing transport never falls back to a local dial.
func NewController(tcp ports.TCP, allowLoopback bool, alarm func(string), peer func(*policy.Session) ports.TunnelPeer) *Provider {
	p := New(tcp, allowLoopback, alarm)
	p.peer = peer
	return p
}

// Reserve both sides of a local route before I/O. A later listener
// cannot turn an approved destination into a chain of Octact tunnels.
func (p *Provider) reserve(t *tunnel) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for other := range p.routes {
		if t.owner == other.owner && t.openID == other.openID {
			return protocol.ErrStream
		}
		if t.targets(other) || other.targets(t) {
			return policy.ErrTarget
		}
	}
	p.routes[t] = struct{}{}
	return nil
}

func (t *tunnel) targets(listener *tunnel) bool {
	if t.owner.Outbound() || !(listener.owner.Local() || listener.owner.Outbound()) {
		return false
	}
	ep := netip.MustParseAddrPort(t.endpoint)
	return ep.Addr().Unmap() == netip.MustParseAddr("127.0.0.1") && ep.Port() == listener.local
}

func (t *tunnel) release() {
	t.provider.mu.Lock()
	delete(t.provider.routes, t)
	t.provider.mu.Unlock()
}

type tunnel struct {
	provider         *Provider
	peer             ports.TunnelPeer
	remoteID         string
	lease            *latch.Lease[*tunnel]
	owner            *policy.Session
	tcp              ports.TCP
	openID, endpoint string
	local            uint16
	listener         ports.Listener
	failed           chan struct{}
	mu               sync.Mutex
	used             map[string]bool
	active           int
	closing          bool
	wg               sync.WaitGroup
}

func (t *tunnel) Exited() <-chan struct{} { return t.failed }

func (t *tunnel) Close() error {
	defer t.release()
	var err error
	if t.listener != nil {
		err = t.listener.Close()
	}
	t.mu.Lock()
	t.closing = true
	t.mu.Unlock()
	t.wg.Wait()
	if t.peer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if e := t.peer.Close(ctx, t.remoteID); e != nil {
			return e
		}
	}
	return err
}

func (p *Provider) Run(ctx context.Context, s *policy.Session, raw []byte) (protocol.Object, error) {
	op, err := protocol.ParseOperation(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, op.Timeout)
	defer cancel()
	if err = protocol.ContextError(ctx.Err()); err != nil {
		return nil, err
	}
	var endpoint string
	var port uint16
	if op.Method == "tunnel.open" {
		dest := op.Payload["destination"].(protocol.Object)
		port = uint16(op.Int("local_port"))
		ip := dest["ip"].(string)
		if strings.Contains(ip, ":") {
			ip = "[" + ip + "]"
		}
		endpoint = ip + ":" + strconv.Itoa((protocol.Operation{Payload: dest}).Int("port"))
	}
	if err = s.Admit(ctx, op, endpoint, raw); err != nil {
		return nil, err
	}
	switch op.Method {
	case "tunnel.open":
		if p.tcp == nil {
			return nil, policy.ErrUnavailable
		}
		if (s.Local() || s.Outbound()) && !p.allowLoopback {
			return nil, policy.ErrScope
		}
		dest := netip.MustParseAddrPort(endpoint)
		if s.Local() && dest.Addr().Unmap() == netip.MustParseAddr("127.0.0.1") && port == dest.Port() {
			return nil, policy.ErrTarget
		}
		l, err := p.tunnels.Open(ctx, s, func(l *latch.Lease[*tunnel]) (*tunnel, error) {
			t := &tunnel{provider: p, lease: l, owner: s, tcp: p.tcp, openID: op.ID, endpoint: endpoint, local: port, failed: make(chan struct{}), used: map[string]bool{}}
			if err := p.reserve(t); err != nil {
				return nil, err
			}
			opened := false
			defer func() {
				if !opened {
					t.release()
				}
			}()
			// Inbound is target-only. Never bind the controller's port here.
			if s.Outbound() {
				if p.peer == nil {
					return nil, policy.ErrUnavailable
				}
				t.peer = p.peer(s)
				if t.peer == nil {
					return nil, policy.ErrUnavailable
				}
				if e := l.Check(false); e != nil {
					return nil, e
				}
				id, e := t.peer.Open(ctx, raw)
				if e != nil {
					return nil, e
				}
				if id == "" {
					return nil, protocol.ErrStream
				}
				t.remoteID = id
			}
			if s.Local() || s.Outbound() {
				rollback := func() {
					if t.Close() != nil {
						p.tunnels.Alarm(l.ID)
					}
				}
				if err := l.Check(false); err != nil {
					rollback()
					return nil, err
				}
				listener, err := p.tcp.Listen(ctx, port)
				if err != nil {
					rollback()
					return nil, protocol.Code("ERR_BUSY")
				}
				t.listener = listener
				t.wg.Go(t.accept)
			}
			opened = true
			return t, nil
		})
		if err != nil {
			return nil, err
		}
		return protocol.Object{"tunnel_id": l.ID}, nil
	case "tunnel.list":
		items := []protocol.Object{}
		for _, l := range p.tunnels.List(s) {
			t := l.Value
			dest := netip.MustParseAddrPort(t.endpoint)
			items = append(items, protocol.Object{"tunnel_id": l.ID, "local_port": t.local, "destination": protocol.Object{"ip": dest.Addr().String(), "port": dest.Port()}})
		}
		return protocol.Object{"items": items}, nil
	case "tunnel.close":
		l, err := p.tunnels.Lookup(s, op.Payload["tunnel_id"].(string))
		if err != nil {
			return nil, err
		}
		if err = l.CloseContext(ctx); err != nil {
			return nil, err
		}
		if err = protocol.ContextError(ctx.Err()); err != nil {
			return nil, err
		}
		return protocol.Object{"ok": true}, nil
	}
	return nil, protocol.ErrMethod
}

// Attach takes ownership of an inbound data stream after demultiplexing.
// Transport binds stream direction and enforces the attachment deadline.
func (p *Provider) Attach(s *policy.Session, raw []byte, stream ports.Stream) error {
	a, err := protocol.Decode(protocol.Attach, raw)
	if err != nil || a["kind"] != "tunnel" || s == nil || s.Local() || s.Outbound() {
		stream.Close()
		return protocol.ErrStream
	}
	l, err := p.tunnels.Lookup(s, a["tunnel_id"].(string))
	if err != nil || a["id"] != l.Value.openID {
		stream.Close()
		return protocol.ErrStream
	}
	return l.Value.forward(stream, a["stream"].(string))
}

func (t *tunnel) accept() {
	for {
		c, err := t.listener.Accept()
		if err != nil {
			close(t.failed)
			return
		}
		t.forward(c, "")
	}
}

func (t *tunnel) forward(c ports.Stream, token string) error {
	t.mu.Lock()
	// Bound the replay set as well as concurrent connections. Exhaustion
	// requires a new lease. Never evict a live lease's used token.
	if t.closing || t.lease.Check(false) != nil || token != "" && (t.used[token] || len(t.used) >= 65536) {
		t.mu.Unlock()
		c.Close()
		return protocol.ErrStream
	}
	if token != "" {
		t.used[token] = true
	}
	if t.active >= 4 {
		t.mu.Unlock()
		c.Close()
		return protocol.ErrLimit
	}
	t.active++
	t.wg.Go(func() {
		defer func() { t.mu.Lock(); t.active--; t.mu.Unlock() }()
		defer c.Close()
		ctx := t.lease.Context()
		interrupt := context.AfterFunc(ctx, func() { c.Close() })
		defer interrupt()
		if t.owner.Check("tunnel.open", t.endpoint) != nil || t.lease.Check(false) != nil {
			return
		}
		dial, cancel := context.WithTimeout(ctx, 3*time.Second)
		dst, err := t.connect(dial)
		cancel()
		if err != nil {
			if token != "" {
				c.Write([]byte{0})
			}
			return
		}
		defer dst.Close()
		stop := context.AfterFunc(ctx, func() { dst.Close() })
		defer stop()
		if t.owner.Check("tunnel.open", t.endpoint) != nil || t.lease.Check(true) != nil {
			return
		}
		if token != "" {
			if n, err := c.Write([]byte{1}); err != nil || n != 1 {
				return
			}
		}
		ports.Forward(c, dst, t.lease.Check)
	})
	t.mu.Unlock()
	return nil
}

func (t *tunnel) connect(ctx context.Context) (ports.Stream, error) {
	if t.peer == nil {
		return t.tcp.Dial(ctx, netip.MustParseAddrPort(t.endpoint))
	}
	var token [32]byte
	rand.Read(token[:])
	raw, err := protocol.Encode(protocol.Attach, protocol.Object{"protocol_version": protocol.Version, "id": t.openID, "tunnel_id": t.remoteID, "kind": "tunnel", "stream": base64.RawURLEncoding.EncodeToString(token[:])})
	if err != nil {
		return nil, err
	}
	return t.peer.Attach(ctx, raw)
}

func (p *Provider) Wait() { p.tunnels.Wait() }
