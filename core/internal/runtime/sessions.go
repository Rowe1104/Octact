package runtime

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/ipc"
	"octact/core/internal/policy"
	p "octact/core/internal/protocol"
	"octact/core/internal/providers/procprov"
	"octact/core/internal/providers/ptyprov"
	"octact/core/internal/providers/tunnelprov"
	"octact/core/internal/transport"
	"octact/core/ports"
)

type ownerKey struct{}

func owner(ctx context.Context) *ipc.Mux { m, _ := ctx.Value(ownerKey{}).(*ipc.Mux); return m }

type routeKey struct {
	alias string
	m     *ipc.Mux
}

func (c *pool) discard(m *ipc.Mux) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.routes {
		if k.m == m {
			delete(c.routes, k)
		}
	}
}

type longSessions struct {
	jobs      *procprov.Provider
	terms     *ptyprov.Provider
	tunnels   *tunnelprov.Provider
	residuals atomic.Int64
	mu        sync.Mutex
	sessions  map[context.Context]*policy.Session
	peers     map[*policy.Session]*transport.Session
}

func (d *daemon) installSessions() {
	d.sessions = make(map[context.Context]*policy.Session)
	d.peers = make(map[*policy.Session]*transport.Session)
	alarm := func(method string) func(string) {
		return func(string) {
			d.residuals.Add(1)
			d.pause()
			_ = d.record(audit.Entry{Method: method, Direction: audit.DirectionLocal, Subject: "system", PolicyGeneration: d.pol.Inspect().Generation}, audit.StageComplete, ioError)
		}
	}
	// The installation must supply a restricted execution host. Never fall
	// back to running commands under the daemon identity.
	exec, dir, _ := d.Host.Isolated()
	procs, _ := exec.(ports.Processes)
	terms, _ := exec.(ports.Terminals)
	d.jobs = procprov.New(procs, dir, alarm("process.kill"))
	d.terms = ptyprov.New(terms, dir, alarm("pty.close"))
	tcp, _ := d.Host.(ports.TCP)
	// Both local tunnel scope and an explicit destination are required.
	d.tunnels = tunnelprov.NewController(tcp, true, alarm("tunnel.close"), func(s *policy.Session) ports.TunnelPeer {
		d.mu.Lock()
		defer d.mu.Unlock()
		if link := d.peers[s]; link != nil {
			return tunnelPeer{link, d.instance}
		}
		return nil
	})
	d.node.InstallTunnel(func(link *transport.Session, raw []byte, stream ports.Stream) error {
		d.mu.Lock()
		s := d.sessions[link.Lifetime()]
		d.mu.Unlock()
		if s == nil || !d.ready() || !d.indicatorReady() {
			return policy.ErrRevoked
		}
		return d.tunnels.Attach(s, raw, stream)
	})
}

type grantKey struct{}
type admission struct {
	session *policy.Session
	raw     []byte
	used    atomic.Bool
}

func consume(ctx context.Context, s *policy.Session, raw []byte) error {
	a, ok := ctx.Value(grantKey{}).(*admission)
	if !ok || a.session != s || !bytes.Equal(raw, a.raw) || !a.used.CompareAndSwap(false, true) {
		return conflict
	}
	return s.Active()
}

func (a access) bind(ctx context.Context, link *transport.Session) (*policy.Session, error) {
	d := a.d
	life := a.v.ctx
	if m := owner(ctx); m != nil {
		life = m.Lifetime()
	}
	if link != nil {
		life = link.Lifetime()
	}
	target := "local"
	if a.authority.Direction == policy.Outbound {
		target = a.authority.BoundAlias
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if s := d.sessions[life]; s != nil && s.Active() == nil {
		return s, nil
	}
	id, err := p.NewUUIDv7(time.Now)
	if err != nil {
		return nil, err
	}
	var s *policy.Session
	b := policy.Binding{Subject: a.subject.Identity, Target: target, Control: id,
		Grant: a.subject.Generation, Ticket: a.gen, Authority: a.authority,
		OwnerDone: life.Done(), Revoked: a.v.ctx.Done(),
		Consume: func(ctx context.Context, raw []byte) error { return consume(ctx, s, raw) }}
	s, err = d.pol.Bind(life, d.stop, b)
	if err != nil {
		return nil, err
	}
	d.sessions[life] = s
	if link != nil {
		d.peers[s] = link
	}
	d.workers.Go(func() {
		select {
		case <-life.Done():
		case <-a.v.ctx.Done():
		}
		d.mu.Lock()
		if d.sessions[life] == s {
			delete(d.sessions, life)
		}
		delete(d.peers, s)
		d.mu.Unlock()
	})
	return s, nil
}

func managed(method string) bool {
	return strings.HasPrefix(method, "process.") || strings.HasPrefix(method, "pty.") || strings.HasPrefix(method, "tunnel.")
}
func (d *daemon) runManaged(ctx context.Context, a access, method string, raw []byte, write bool) (object, error) {
	link := transport.Control(ctx)
	if a.authority.Direction == policy.Inbound && link == nil {
		return nil, auth
	}
	if a.authority.Direction == policy.Outbound {
		var err error
		link, err = d.session(ctx, a.v, a.authority.BoundAlias)
		if err != nil {
			return nil, err
		}
	}
	s, err := a.bind(ctx, link)
	if err != nil {
		return nil, err
	}
	if write {
		ctx = context.WithValue(ctx, grantKey{}, &admission{session: s, raw: raw})
	}
	switch {
	case strings.HasPrefix(method, "process."):
		return d.jobs.Run(ctx, s, raw)
	case strings.HasPrefix(method, "pty."):
		return d.terms.Run(ctx, s, raw)
	default:
		return d.tunnels.Run(ctx, s, raw)
	}
}

type tunnelPeer struct {
	*transport.Session
	instance
}

func (t tunnelPeer) Open(ctx context.Context, raw []byte) (string, error) {
	req, e := p.Decode(p.Request, raw)
	if e != nil {
		return "", e
	}
	response, e := t.Call(ctx, req, nil)
	if e != nil {
		return "", e
	}
	r, e := extract(response)
	return text(r, "tunnel_id"), e
}
func (t tunnelPeer) Close(ctx context.Context, tunnel string) error {
	if !t.Active() {
		return nil
	} // loss of control already revokes the target lease
	rid, e := p.NewUUIDv7(time.Now)
	if e != nil {
		return e
	}
	if e = t.note(rid); e != nil {
		return e
	}
	id, e := p.NewUUIDv7(time.Now)
	if e != nil {
		return e
	}
	rsp, e := t.Call(ctx, object{"jsonrpc": "2.0", "method": "tunnel.close", "id": id, "params": object{"timeout_ms": 3000, "request_id": rid, "payload": object{"tunnel_id": tunnel}}}, nil)
	if e != nil {
		return e
	}
	_, e = extract(rsp)
	return e
}
