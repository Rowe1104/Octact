//go:build octact_native && octact_ice_lab

package offlineice

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/logging"
)

// A round owns its socket from bind through shutdown. The caller serializes
// signaling, starts checks once, then gives only the adapter to quic-go.
type round struct {
	s         *socket
	source    *observer
	standard  *cardIdentity
	proof     string
	agent     *ice.Agent
	offer     []byte
	remote    card
	started   bool
	closeOnce func() error
}

func prepare(ctx context.Context, conn *net.UDPConn, p approval) (*round, error) {
	if err := p.valid(time.Now()); err != nil {
		return nil, err
	}
	bound := endpoint(conn.LocalAddr())
	if bound.Addr() != loop || bound.Addr() != p.Local.Addr() || bound == p.Remote {
		return nil, errDenied
	}
	s := &socket{PacketConn: conn, bound: bound, policy: p}
	return gather(ctx, s, nil, "")
}

// The private courier supplies the reserved pair after both observations.
// Neither a signed mapping nor an incoming card can grant a destination.
func prepareObserved(ctx context.Context, s *socket, o observer, ports [2]addr, candidate addr, proof string) (*round, error) {
	p := s.policy
	p.Local, p.Remote = ports[0], ports[1]
	if p.valid(time.Now()) != nil || p.Local != candidate || p.Remote == s.bound || p.Remote == o.Front ||
		!o.verify(p, candidate, proof) {
		return nil, errDenied
	}
	s.policy = p
	return gather(ctx, s, &o, proof)
}

func network(a addr) ice.NetworkType {
	if a.Addr().Is6() {
		return ice.NetworkTypeUDP6
	}
	return ice.NetworkTypeUDP4
}

func gather(ctx context.Context, s *socket, source *observer, proof string) (*round, error) {
	bound, p := s.bound, s.policy
	ip := bound.Addr()
	opts := []ice.AgentOption{
		ice.WithNet(labNet{s: s}), ice.WithIncludeLoopback(),
		ice.WithNetworkTypes([]ice.NetworkType{network(bound)}),
		ice.WithCandidateTypes([]ice.CandidateType{ice.CandidateTypeHost}),
		ice.WithMulticastDNSMode(ice.MulticastDNSModeDisabled),
		ice.WithUrls(nil), ice.WithDisableActiveTCP(),
		ice.WithRemoteIPFilter(func(remote net.IP) bool { return remote.Equal(p.Remote.Addr().AsSlice()) }),
		ice.WithLoggerFactory(&logging.DefaultLoggerFactory{Writer: io.Discard, DefaultLogLevel: logging.LogLevelDisabled}),
	}
	if s.observing.Load() {
		opts = append(opts, ice.WithUDPMux(oneBinding{s}))
	}
	if p.Local != bound {
		opts = append(opts, ice.WithAddressRewriteRules(ice.AddressRewriteRule{
			Local: ip.String(), External: []string{p.Local.Addr().String()}, AsCandidateType: ice.CandidateTypeHost,
			OriginalPort: int(bound.Port()), NewPort: int(p.Local.Port()),
		}))
	}
	a, err := ice.NewAgentWithOptions(opts...)
	if err != nil {
		return nil, errBlocked
	}
	r := &round{s: s, source: source, proof: proof, agent: a, closeOnce: sync.OnceValue(a.GracefulClose)}
	done := make(chan struct{})
	if a.OnCandidate(func(c ice.Candidate) {
		if c == nil {
			close(done)
		}
	}) != nil || a.GatherCandidates() != nil {
		r.Close()
		return nil, errBlocked
	}
	select {
	case <-ctx.Done():
		r.Close()
		return nil, ctx.Err()
	case <-done:
	}
	cs, err := a.GetLocalCandidates()
	if err != nil || len(cs) != 1 || !matches(cs[0], p.Local) || !s.boundOnce.Load() {
		r.Close()
		return nil, errDenied
	}
	return r, nil
}

func matches(c ice.Candidate, a addr) bool {
	return c != nil && c.Type() == ice.CandidateTypeHost && c.NetworkType() == network(a) &&
		c.Component() == ice.ComponentRTP && c.Address() == a.Addr().String() && c.Port() == int(a.Port())
}

func (r *round) exchange(offer []byte) ([]byte, error) {
	p := r.s.policy
	if len(r.offer) != 0 || r.started || r.s.valid(time.Now()) != nil {
		return nil, errDenied
	}
	if !p.Offerer {
		c, err := r.receive(offer, nil)
		if err != nil {
			return nil, err
		}
		r.remote = c
	} else if len(offer) != 0 {
		return nil, errDenied
	}
	u, pwd, err := r.agent.GetLocalUserCredentials()
	if err != nil {
		return nil, errDenied
	}
	local := p.outgoing(u, pwd, offer)
	if r.source != nil {
		local.observed(r.proof)
	}
	raw := encode(local)
	if r.standard != nil {
		raw = r.standard.sign(raw)
	}
	r.offer = append([]byte(nil), raw...)
	return raw, nil
}

func (r *round) receive(raw, offer []byte) (card, error) {
	p := r.s.policy
	if r.standard != nil {
		if err := r.s.valid(time.Now()); err != nil {
			return card{}, err
		}
		return r.standard.verifyCard(p, raw, offer, time.Now())
	}
	return p.acceptFrom(raw, offer, time.Now(), r.source)
}

func (r *round) connect(ctx context.Context, answer []byte) (net.PacketConn, error) {
	s, p := r.s, r.s.policy
	if r.started || len(r.offer) == 0 {
		return nil, errDenied
	}
	r.started = true
	connected := false
	defer func() {
		if !connected {
			r.Close()
		}
	}()
	if p.Offerer {
		c, err := r.receive(answer, r.offer)
		if err != nil {
			return nil, err
		}
		r.remote = c
	} else if len(answer) != 0 {
		return nil, errDenied
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.valid(time.Now()); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	candidate, err := ice.NewCandidateHost(&ice.CandidateHostConfig{
		Network: "udp", Address: p.Remote.Addr().String(), Port: int(p.Remote.Port()), Component: ice.ComponentRTP,
	})
	if err != nil || r.agent.AddRemoteCandidate(candidate) != nil {
		return nil, errDenied
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	dial := r.agent.Accept
	if p.Offerer {
		dial = r.agent.Dial
	}
	s.active.Store(true)
	c, err := dial(ctx, r.remote.Ufrag, r.remote.Password)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, errBlocked
	}
	pair, err := r.agent.GetSelectedCandidatePair()
	stats, ok := r.agent.GetSelectedCandidatePairStats()
	if err != nil || pair == nil || !ok || !stats.Nominated || stats.State != ice.CandidatePairStateSucceeded ||
		!matches(pair.Local, p.Local) || !matches(pair.Remote, p.Remote) || endpoint(c.RemoteAddr()) != p.Remote ||
		endpoint(s.LocalAddr()) != s.bound || s.checks.Load() == 0 || !s.live() {
		return nil, errDenied
	}
	// v4.4.11 caches the candidate IP and pre-rewrite port in LocalAddr.
	// Check the actual bind and published tuple independently above.
	if a := endpoint(c.LocalAddr()); a != p.Local && (a.Addr() != p.Local.Addr() || a.Port() != s.bound.Port()) {
		return nil, errDenied
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	connected = true
	return &adapter{round: r, c: c}, nil
}

func (r *round) Close() error {
	r.s.active.Store(false)
	return errors.Join(r.closeOnce(), r.s.Close())
}

type adapter struct {
	*round
	c       *ice.Conn
	writeBy atomic.Pointer[time.Time]
}

func (a *adapter) LocalAddr() net.Addr { return udp(a.s.policy.Local) }
func (a *adapter) ReadFrom(b []byte) (int, net.Addr, error) {
	if !a.s.live() {
		return 0, nil, net.ErrClosed
	}
	n, err := a.c.Read(b)
	if err != nil {
		return 0, nil, err
	}
	if !a.s.live() || endpoint(a.c.RemoteAddr()) != a.s.policy.Remote {
		return 0, nil, net.ErrClosed
	}
	return n, udp(a.s.policy.Remote), nil
}

func (a *adapter) WriteTo(b []byte, to net.Addr) (int, error) {
	if !a.s.live() {
		return 0, net.ErrClosed
	}
	if endpoint(to) != a.s.policy.Remote || endpoint(a.c.RemoteAddr()) != a.s.policy.Remote {
		return 0, errDenied
	}
	if d := a.writeBy.Load(); d != nil && !d.IsZero() && !time.Now().Before(*d) {
		return 0, os.ErrDeadlineExceeded
	}
	n, err := a.c.Write(b)
	// Pion may return a short write without the underlying UDP error.
	if n != len(b) && err == nil {
		return n, io.ErrShortWrite
	}
	return n, err
}

func (a *adapter) SetReadDeadline(t time.Time) error { return a.c.SetReadDeadline(t) }
func (a *adapter) SetWriteDeadline(t time.Time) error {
	a.writeBy.Store(&t)
	return a.c.SetWriteDeadline(t)
}

func (a *adapter) SetDeadline(t time.Time) error {
	return errors.Join(a.SetReadDeadline(t), a.SetWriteDeadline(t))
}
