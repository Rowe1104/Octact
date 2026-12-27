package transport

import (
	"context"
	"maps"
	"net"
	"slices"
	"sync"
	"time"

	"octact/core/internal/identity"
	p "octact/core/internal/protocol"
)

type leaseKey struct{}

func ControlLease(ctx context.Context) [16]byte {
	if l, ok := ctx.Value(leaseKey{}).(*lease); ok {
		return l.id
	}
	return [16]byte{}
}

// Install is called before the first activation. Only the authenticated
// inbound lease supplies the subject. No routing fields come from the peer.
func (n *Node) Install(methods []string, h func(context.Context, identity.Peer, p.Object, *DataStream) (p.Object, error)) {
	n.methods = slices.Clone(methods)
	n.handle = func(ctx context.Context, r p.Object, d *DataStream) (p.Object, error) {
		l, ok := ctx.Value(leaseKey{}).(*lease)
		if !ok || !l.in || l.pair || !l.valid() {
			return nil, revoked
		}
		return h(ctx, l.peer, r, d)
	}
}

func (n *Node) Peers(in bool) map[string]identity.Peer {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := maps.Clone(n.book(in).Peers)
	if in && n.tempIn != nil {
		out[n.tempIn.FP] = *n.tempIn
	}
	if !in && n.tempOut != nil {
		out[n.tempOut.Name] = *n.tempOut
	}
	for k, v := range out {
		v.Scopes = slices.Clone(v.Scopes)
		v.Endpoints = slices.Clone(v.Endpoints)
		out[k] = v
	}
	return out
}

// GuestConnected observes authenticated business leases only. A successful
// pairing reply alone cannot keep a lost or abandoned share alive.
func (n *Node) GuestConnected(in bool) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	peer := n.tempOut
	if in {
		peer = n.tempIn
	}
	if peer == nil {
		return false
	}
	for l := range n.active {
		if !l.pair && l.in == in && l.peer.Generation == peer.Generation && l.peer.FP == peer.FP && l.validLocked() {
			return true
		}
	}
	return false
}

// Grant fences exactly one peer before any storage wait. Recovery selects
// the tombstone if persistence or activation is interrupted.
func (n *Node) Grant(fp string, g uint64, scopes []string, shrink bool) (uint64, error) {
	n.commit.Lock()
	defer n.commit.Unlock()
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.tempIn != nil && n.tempIn.FP == fp {
		return 0, denied
	}
	old, ok := n.in.Peers[fp]
	if !ok {
		return 0, auth
	}
	if old.Generation != g {
		return 0, p.Code("ERR_REQUEST_CONFLICT")
	}
	epoch := n.epoch
	if !validScopes(scopes) || n.fault || n.in.Revision == ^uint64(0) {
		return 0, auth
	}
	if shrink {
		for _, s := range scopes {
			if !slices.Contains(old.Scopes, s) {
				return 0, auth
			}
		}
	} else if !n.allowed("grant", identity.Peer{FP: fp, Scopes: scopes}) {
		return 0, p.Code("ERR_SCOPE_DENIED")
	}
	for l := range n.active {
		if l.in && l.peer.FP == fp {
			l.cancel()
		}
	}
	delete(n.in.Peers, fp)
	old.Scopes = slices.Clone(scopes)
	// persist sees the removed entry as its safe snapshot. Its journal
	// also covers Stop arriving during either save or finalization.
	if err := n.persist(true, fp, old, func() bool { return shrink || epoch == n.epoch && n.allowed("grant", old) }); err != nil {
		return 0, err
	}
	return n.in.Revision, nil
}

type routeStat struct {
	at  time.Time
	rtt time.Duration
}

func (n *Node) remember(fp, ep string, rtt time.Duration) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.routes == nil || len(n.routes) >= 256 {
		n.routes = map[string]routeStat{}
	}
	n.routes[fp+ep] = routeStat{n.now(), rtt}
}
func (n *Node) candidates(r identity.Peer) []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	eps := slices.Clone(r.Endpoints)
	now := n.now()
	score := func(ep string) time.Duration {
		v, ok := n.routes[r.FP+ep]
		if !ok || now.Sub(v.at) > 5*time.Minute {
			return time.Hour
		}
		return v.rtt + now.Sub(v.at)/1000
	}
	slices.SortStableFunc(eps, func(a, b string) int { return int((score(a) - score(b)) / time.Microsecond) })
	return eps
}
func (s *Session) OS() string   { return s.remoteOS }
func (s *Session) Active() bool { return s.valid() }

type Listener struct {
	sockets []net.Listener
	cancel  context.CancelFunc
	done    chan struct{}
}

func (n *Node) Listen(parent context.Context, address string) (*Listener, error) {
	ep, err := endpoint(address)
	if err != nil {
		return nil, auth
	}
	tcp, err := net.ListenTCP("tcp", net.TCPAddrFromAddrPort(ep))
	if err != nil {
		return nil, unreachable
	}
	return n.ServePrivate(parent, []net.Listener{tcp}), nil
}

// ServePrivate owns already bound sockets. Each accepted connection still
// passes endpoint checks, policy, mutual TLS and the admission budgets.
func (n *Node) ServePrivate(parent context.Context, sockets []net.Listener) *Listener {
	ctx, cancel := context.WithCancel(parent)
	l := &Listener{sockets, cancel, make(chan struct{})}
	var wg sync.WaitGroup
	for _, socket := range sockets {
		wg.Go(func() {
			defer cancel()
			context.AfterFunc(ctx, func() { socket.Close() })
			for {
				c, e := socket.Accept()
				if e != nil {
					return
				}
				wg.Go(func() {
					if s, _ := n.Accept(ctx, c); s != nil {
						<-s.Done()
					}
				})
			}
		})
	}
	go func() { wg.Wait(); close(l.done) }()
	return l
}
func (l *Listener) Stop() {
	l.cancel()
	for _, socket := range l.sockets {
		socket.Close()
	}
}
func (l *Listener) Done() <-chan struct{} { return l.done }
func (l *Listener) Wait()                 { <-l.done }

func Probe(ctx context.Context, address string) (string, error) {
	ep, e := endpoint(address)
	if e != nil {
		return "", denied
	}
	d := net.Dialer{Timeout: 2 * time.Second}
	c, e := d.DialContext(ctx, "tcp", ep.String())
	if e != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "unreachable", nil
	}
	c.Close()
	return "ok", nil
}
func PrivateCount() (int, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return 0, storage
	}
	count := 0
	for _, a := range addrs {
		if ip, _, e := net.ParseCIDR(a.String()); e == nil && ip.IsPrivate() {
			count++
		}
	}
	return min(count, 128), nil
}
