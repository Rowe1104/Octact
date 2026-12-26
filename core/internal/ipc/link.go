package ipc

import (
	"context"
	"crypto/subtle"
	"io"
	"slices"
	"sync"
	"time"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

const (
	ErrAuth    protocol.Code = "ERR_AUTH_FAILED"
	ErrPaused  protocol.Code = "ERR_REMOTE_PAUSED"
	ErrTimeout protocol.Code = "ERR_TIMEOUT"
)

// Config is selected by the local owner, never by a hello. Peer must be
// independently authorized by the launcher for this role and endpoint.
type Config struct {
	Link       LinkKind
	Instance   string
	Endpoint   ports.IPCEndpoint
	Role, Peer Role
	AcceptMCP  bool // API listener explicitly accepts either authenticated client role.
	Authorize  func(ports.PeerIdentity, Role) bool
	Generation uint64
	// Private nonce delivered over an inherited handle for C or the indicator.
	PrivateNonce string
	Session      *Session
	Indicator    *Gate
	Invitations  *Invitations
	Display      func(context.Context, []byte) error
	Pause        func()
}

func (c Config) initiator() bool {
	if c.Link == LinkA {
		return c.Role != RoleDaemon
	}
	return c.Role == RoleDaemon || c.Link == LinkC && c.Role == RoleAgent
}

func (c Config) valid(conn ports.IPCConn) bool {
	p := conn.Peer()
	if !ports.ValidInstanceID(c.Instance) || !p.Verified || p.AccountID == "" || c.Authorize == nil || !c.Authorize(p, c.Peer) {
		return false
	}
	from, to := c.Role, c.Peer
	if !c.initiator() {
		from, to = to, from
	}
	switch c.Link {
	case LinkA:
		if c.Endpoint != conn.Endpoint() || c.Generation != 0 || to != RoleDaemon || !slices.Contains(AllowedClientRoles(c.Endpoint), from) {
			return false
		}
		if c.Endpoint == ports.EndpointStop && !c.initiator() && c.Pause == nil {
			return false
		}
		if c.Indicator != nil || c.PrivateNonce != "" {
			return from == RoleDesktop && c.Endpoint == ports.EndpointAPI && (c.initiator() && ValidNonce(c.PrivateNonce) && c.Indicator == nil || !c.initiator() && c.Indicator != nil && c.PrivateNonce == "")
		}
		return true
	case LinkB, LinkC:
		if c.Session == nil || c.Generation == 0 || c.Indicator != nil || c.Endpoint != "" || conn.Endpoint() != "" {
			return false
		}
		if c.Link == LinkB {
			return from == RoleDaemon && to == RoleAgent && c.PrivateNonce == ""
		}
		return (from == RoleDaemon || from == RoleAgent) && to == RoleGUI && ValidNonce(c.PrivateNonce)
	}
	return false
}

// Session is a single seat. An interrupted generation cannot become ready
// again. The freeze callback revokes any downstream helper and input leases.
type Session struct {
	mu            sync.Mutex
	generation    uint64
	active, ready bool
	Freeze        func(uint64)
}

func (s *Session) claim(g uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active || g <= s.generation {
		return false
	}
	s.generation = g
	s.active = true
	s.ready = false
	return true
}

func (s *Session) Ready(g uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active && s.generation == g && s.ready
}
func (s *Session) transition(g uint64, state SessionState) bool {
	s.mu.Lock()
	if !s.active || s.generation != g || state == StateReady && s.ready {
		s.mu.Unlock()
		return false
	}
	s.ready = state == StateReady
	s.active = s.ready
	s.mu.Unlock()
	if state != StateReady && s.Freeze != nil {
		s.Freeze(g)
	}
	return true
}

func hello(conn ports.IPCConn, c *Config) error {
	nonce := c.PrivateNonce
	first := c.initiator()
	if c.Link == LinkC {
		first = !first
	}
	send := func() error {
		b, err := EncodeHello(HelloMessage{1, c.Instance, c.Role, c.Generation, nonce})
		if err != nil {
			return err
		}
		defer clear(b)
		return WriteFrame(conn, Frame{KindJSON, 0, b})
	}
	if first {
		if nonce == "" {
			var err error
			nonce, err = GenerateNonce()
			if err != nil {
				return err
			}
		}
		if err := send(); err != nil {
			return err
		}
	}
	f, err := ReadFrame(conn)
	if err != nil {
		return err
	}
	defer clear(f.Body)
	h, err := DecodeHello(f.Body)
	validRole := h.Role == c.Peer
	if !validRole && c.Link == LinkA && !first && c.Peer == RoleCLI {
		allowed := c.Endpoint == ports.EndpointStop && h.Role == RoleDesktop || c.AcceptMCP && c.Endpoint == ports.EndpointAPI && h.Role == RoleMCP
		validRole = allowed && c.Authorize(conn.Peer(), h.Role)
	}
	if err != nil || f.Channel != 0 || f.Kind != KindJSON || !validRole || h.Instance != c.Instance || h.Generation != c.Generation {
		return ErrAuth
	}
	if nonce != "" && subtle.ConstantTimeCompare([]byte(nonce), []byte(h.Nonce)) != 1 {
		return ErrAuth
	}
	if c.Indicator != nil && !c.Indicator.authenticate(c.Instance, conn.Peer(), h.Nonce) {
		return ErrAuth
	}
	if !first {
		c.Peer = h.Role
		nonce = h.Nonce
		return send()
	}
	return nil
}

// Open takes ownership of conn. Closing it must interrupt both reads and writes.
func Open(ctx context.Context, conn ports.IPCConn, c Config) (*Mux, error) {
	until := time.Now().Add(DefaultHandshakeTimeout)
	// A pipe may already have consumed a prefix for OS impersonation.
	if c, ok := conn.(interface{ HandshakeDeadline() time.Time }); ok {
		if d := c.HandshakeDeadline(); !d.IsZero() && d.Before(until) {
			until = d
		}
	}
	deadline, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	stop := context.AfterFunc(deadline, func() { _ = conn.Close() })
	if deadline.Err() != nil || !c.valid(conn) || c.Link != LinkA && !c.Session.claim(c.Generation) {
		stop()
		_ = conn.Close()
		return nil, ErrAuth
	}
	err := hello(conn, &c)
	if !stop() || deadline.Err() != nil {
		err = ErrTimeout
	}
	if err != nil {
		if c.Link != LinkA {
			c.Session.transition(c.Generation, StateGone)
		}
		if c.Indicator != nil {
			c.Indicator.Pause()
		}
		_ = conn.Close()
		return nil, err
	}
	dedicated := c.Indicator != nil || c.PrivateNonce != "" && c.Link == LinkA
	c.PrivateNonce = ""
	life, end := context.WithCancel(ctx)
	m := &Mux{
		cfg: c, conn: conn, ctx: life, end: end, watch: dedicated, next: 1,
		calls: make(map[uint32]*Channel), ids: map[string]bool{},
		incoming: make(chan *Channel, MaxInFlight), done: make(chan struct{}),
	}
	m.idle = time.AfterFunc(DefaultIdleTimeout, m.abort)
	m.wg.Go(m.readLoop)
	m.wg.Go(m.heartbeat)
	go func() {
		<-life.Done()
		if c.Indicator != nil {
			c.Indicator.Pause()
		}
		if c.Link != LinkA {
			c.Session.transition(c.Generation, StateGone)
		}
		_ = conn.Close()
		m.wg.Wait()
		m.idle.Stop()
		m.mu.Lock()
		for _, ch := range m.calls {
			ch.dispose()
		}
		m.mu.Unlock()
		close(m.done)
	}()
	return m, nil
}

// ProbeStop verifies both directions without changing the pause latch. A
// successful OS open alone does not establish that the independent loop runs.
func ProbeStop(ctx context.Context, l ports.LocalIPC, c Config) error {
	if c.Link != LinkA || c.Endpoint != ports.EndpointStop || !c.initiator() {
		return ErrAuth
	}
	conn, err := l.Dial(ctx, c.Instance, ports.EndpointStop)
	if err != nil {
		return err
	}
	m, err := Open(ctx, conn, c)
	if err != nil {
		return err
	}
	m.Close()
	return nil
}

// StartOrWait returns the exclusive lock to the starter. All other callers
// wait for an authenticated readiness probe and never start a second owner.
func StartOrWait(ctx context.Context, local ports.LocalIPC, id string, ready func(context.Context) bool) (ports.InstanceLock, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if ready == nil || !ports.ValidInstanceID(id) {
		return nil, ErrAuth
	}
	lock, won, err := local.AcquireLock(id)
	if err != nil || won {
		return lock, err
	}
	ctx, cancel := context.WithTimeout(ctx, DefaultStartupWaitTimeout)
	defer cancel()
	for delay := 10 * time.Millisecond; ; delay = min(2*delay, 250*time.Millisecond) {
		if ready(ctx) && ctx.Err() == nil {
			return nil, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

type Mux struct {
	cfg      Config
	conn     ports.IPCConn
	watch    bool
	ctx      context.Context
	end      context.CancelFunc
	done     chan struct{}
	wg       sync.WaitGroup
	idle     *time.Timer
	write    sync.Mutex
	mu       sync.Mutex
	next     uint32
	ids      map[string]bool
	calls    map[uint32]*Channel
	incoming chan *Channel
	pause    chan struct{}
}

func (m *Mux) abort()                    { m.end() }
func (m *Mux) MCP() bool                 { return m.cfg.Role == RoleMCP || m.cfg.Peer == RoleMCP }
func (m *Mux) Lifetime() context.Context { return m.ctx }
func (m *Mux) Done() <-chan struct{}     { return m.done }
func (m *Mux) Close()                    { m.abort(); <-m.done }
func (m *Mux) Accept(ctx context.Context) (*Channel, error) {
	select {
	case ch := <-m.incoming:
		if m.ctx.Err() == nil {
			return ch, nil
		}
	case <-m.ctx.Done():
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return nil, io.ErrClosedPipe
}
func (m *Mux) heartbeat() {
	t := time.NewTicker(DefaultPingInterval)
	defer t.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-t.C:
			if m.control(Object{"op": "ping"}) != nil {
				return
			}
		}
	}
}
func (m *Mux) control(o Object) error {
	b, err := EncodeJSONObject(o)
	if err != nil {
		return err
	}
	m.write.Lock()
	defer m.write.Unlock()
	return m.transmit(Frame{KindJSON, 0, b})
}
func (m *Mux) transmit(f Frame) error {
	if m.ctx.Err() != nil {
		return io.ErrClosedPipe
	}
	timer := time.AfterFunc(DefaultStreamStallTimeout, m.abort)
	defer timer.Stop()
	err := WriteFrame(m.conn, f)
	if err != nil {
		m.abort()
	}
	return err
}

func (m *Mux) State(state SessionState) error {
	c := m.cfg
	if c.Link == LinkA || !state.Valid() || !c.Session.transition(c.Generation, state) {
		return ErrAuth
	}
	err := m.control(Object{"op": "state", "generation": c.Generation, "state": state})
	if state != StateReady {
		m.abort()
	}
	return err
}

func (m *Mux) Pause(ctx context.Context) error {
	if m.cfg.Endpoint != ports.EndpointStop || !m.cfg.initiator() {
		return ErrAuth
	}
	m.mu.Lock()
	if m.pause != nil {
		m.mu.Unlock()
		return protocol.ErrRequest
	}
	ack := make(chan struct{})
	m.pause = ack
	m.mu.Unlock()
	stop := context.AfterFunc(ctx, m.abort)
	defer stop()
	if err := m.control(Object{"op": "pause"}); err != nil {
		return err
	}
	select {
	case <-ack:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-m.ctx.Done():
		return io.ErrClosedPipe
	}
}

func (m *Mux) onControl(o Object) error {
	c := m.cfg
	switch o["op"] {
	case "ping":
		return nil
	case "state":
		if c.Link == LinkA || number(o, "generation") != c.Generation {
			return ErrAuth
		}
		state := SessionState(str(o, "state"))
		if !c.Session.transition(c.Generation, state) {
			return ErrAuth
		}
		if state != StateReady {
			m.abort()
		}
		return nil
	case "pause":
		if c.Endpoint == ports.EndpointStop && !c.initiator() {
			c.Pause()
			return m.control(Object{"jsonrpc": "2.0", "id": "pause", "result": Object{"ok": true}})
		}
	case nil:
		if c.Endpoint == ports.EndpointStop && c.initiator() && o["id"] == "pause" {
			r, _ := o["result"].(Object)
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.pause != nil && validResult("pause", r) {
				close(m.pause)
				m.pause = nil
				return nil
			}
		}
	}
	return protocol.ErrRequest
}
