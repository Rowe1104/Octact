//go:build octact_native && octact_ice_lab

package offlineice

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/stun/v4"
	"github.com/pion/transport/v5"
	"octact/core/internal/config"
)

func udp(a addr) *net.UDPAddr { return net.UDPAddrFromAddrPort(a) }
func endpoint(a net.Addr) addr {
	u, ok := a.(*net.UDPAddr)
	if !ok || u == nil || u.Port < 1 || u.Port > 65535 || u.Zone != "" {
		return addr{}
	}
	return netip.AddrPortFrom(u.AddrPort().Addr().Unmap(), uint16(u.Port))
}

// Like P0-C, expose a synthetic network with no stdnet delegate. There is
// exactly one host address and one handoff of the already bound socket.
type labNet struct {
	transport.Net
	s *socket
}

func (f labNet) Interfaces() ([]*transport.Interface, error) {
	i := transport.NewInterface(net.Interface{Index: 1, MTU: 1500, Name: "fixture", Flags: net.FlagUp | net.FlagLoopback})
	ip := f.s.bound.Addr()
	i.AddAddress(&net.IPNet{IP: ip.AsSlice(), Mask: net.CIDRMask(ip.BitLen(), ip.BitLen())})
	return []*transport.Interface{i}, nil
}

func (f labNet) ListenUDP(network string, l *net.UDPAddr) (transport.UDPConn, error) {
	if (network != "udp" && network != "udp4") || l == nil || l.Zone != "" || l.Port != 0 || !l.IP.Equal(loop.AsSlice()) || !f.s.boundOnce.CompareAndSwap(false, true) {
		f.s.rejected.Add(1)
		return nil, errDenied
	}
	return f.s, nil
}

// The observed path uses the UDPMux interface solely for one handoff.
// No mux reader or additional socket. Pion interface enumeration otherwise
// excludes ::1 as IPv4-compatible in v4.4.11.
type oneBinding struct{ s *socket }

func (m oneBinding) GetListenAddresses() []net.Addr { return []net.Addr{udp(m.s.bound)} }
func (m oneBinding) RemoveConnByUfrag(string)       {}
func (m oneBinding) Close() error                   { return m.s.Close() }
func (m oneBinding) GetConn(u string, a net.Addr) (net.PacketConn, error) {
	if u == "" || endpoint(a) != m.s.bound || m.s.reading.Load() || !m.s.boundOnce.CompareAndSwap(false, true) {
		m.s.rejected.Add(1)
		return nil, errDenied
	}
	return m.s, nil
}

// Do not embed UDPConn: its address-port and ancillary methods would bypass
// the filter. Never learn peer-reflexive destinations from incoming packets.
type socket struct {
	net.PacketConn
	bound  addr
	policy approval
	// Non-nil only for a separately authorized field path. An invalid
	// physical binding retires the round, even if the address later returns.
	permit                                           func() bool
	window                                           atomic.Pointer[packetWindow]
	observing, boundOnce, reading, active, closed    atomic.Bool
	overlaps, rejected, filtered, checks, data, sent atomic.Int64
	onCheck                                          func()
	probes                                           atomic.Int64
	closeOnce                                        sync.Once
	buf                                              [65536]byte
}

// A single UDP reader survives the transition from ICE to pairing and
// status. Keep the phase that admitted an in-flight snapshot so a transition
// cannot renew a packet whose original deadline has already passed.
type packetWindow struct {
	ctx   context.Context
	until time.Time
}

func (w *packetWindow) err() error {
	if w == nil {
		return nil
	}
	if err := w.ctx.Err(); err != nil {
		return err
	}
	now := time.Now()
	if d, ok := w.ctx.Deadline(); ok && !now.Before(d) {
		return context.DeadlineExceeded
	}
	if !now.Before(w.until) {
		return context.DeadlineExceeded
	}
	return nil
}

func (s *socket) withinWindow() bool {
	return !s.closed.Load() && time.Now().Unix() < s.policy.Until && s.window.Load().err() == nil
}

func (s *socket) live() bool {
	w := s.window.Load()
	return s.active.Load() && s.withinWindow() && (s.permit == nil || s.permit()) &&
		s.active.Load() && w.err() == nil && s.withinWindow()
}

func (s *socket) valid(now time.Time) error {
	if s.permit == nil {
		return s.policy.valid(now)
	}
	if err := s.window.Load().err(); err != nil {
		return err
	}
	if _, _, ok := config.InvitePair(s.policy.Local.String(), s.policy.Remote.String()); !ok {
		return errDenied
	}
	allowed := s.permit()
	if err := s.window.Load().err(); err != nil {
		return err
	}
	if !allowed {
		return errDenied
	}
	return s.policy.validWindow(time.Now())
}

func (s *socket) Close() error {
	var err error
	s.closeOnce.Do(func() { s.closed.Store(true); err = s.PacketConn.Close() })
	return err
}

func (s *socket) ReadFrom(b []byte) (int, net.Addr, error) {
	if !s.reading.CompareAndSwap(false, true) {
		s.overlaps.Add(1)
		return 0, nil, errDenied
	}
	defer s.reading.Store(false)
	for {
		n, from, err := s.PacketConn.ReadFrom(s.buf[:])
		if err != nil {
			return 0, nil, err
		}
		if !s.live() || endpoint(from) != s.policy.Remote || n > len(b) || n == 0 {
			s.filtered.Add(1)
			continue
		}
		if stun.IsMessage(s.buf[:n]) {
			s.checks.Add(1)
		} else {
			s.data.Add(1)
		}
		return copy(b, s.buf[:n]), udp(s.policy.Remote), nil
	}
}

func (s *socket) WriteTo(b []byte, to net.Addr) (int, error) {
	w := s.window.Load()
	if !s.live() {
		return 0, net.ErrClosed
	}
	if endpoint(to) != s.policy.Remote || endpoint(s.LocalAddr()) != s.bound {
		s.rejected.Add(1)
		return 0, errDenied
	}
	if !s.active.Load() || w.err() != nil || !s.withinWindow() {
		return 0, net.ErrClosed
	}
	n, err := s.PacketConn.WriteTo(b, udp(s.policy.Remote))
	if err == nil {
		s.sent.Add(1)
		if s.onCheck != nil && stun.IsMessage(b) {
			s.onCheck()
		}
	}
	return n, err
}

func (*socket) RemoteAddr() net.Addr { return nil }
func (s *socket) SetReadBuffer(n int) error {
	if c, ok := s.PacketConn.(interface{ SetReadBuffer(int) error }); ok {
		return c.SetReadBuffer(n)
	}
	return errDenied
}
func (s *socket) SetWriteBuffer(n int) error {
	if c, ok := s.PacketConn.(interface{ SetWriteBuffer(int) error }); ok {
		return c.SetWriteBuffer(n)
	}
	return errDenied
}
func (*socket) Read([]byte) (int, error)  { return 0, errDenied }
func (*socket) Write([]byte) (int, error) { return 0, errDenied }
func (*socket) ReadMsgUDP([]byte, []byte) (int, int, int, *net.UDPAddr, error) {
	return 0, 0, 0, nil, errDenied
}

func (*socket) WriteMsgUDP([]byte, []byte, *net.UDPAddr) (int, int, error) { return 0, 0, errDenied }
func (s *socket) ReadFromUDP(b []byte) (int, *net.UDPAddr, error) {
	n, a, err := s.ReadFrom(b)
	if err != nil {
		return 0, nil, err
	}
	return n, a.(*net.UDPAddr), nil
}

func (s *socket) WriteToUDP(b []byte, a *net.UDPAddr) (int, error) { return s.WriteTo(b, a) }

type result struct {
	Sent, Checks, Data, Filtered, Rejected, Overlap int64
	Bound, Closed                                   bool
	Probes                                          int64
}

func (s *socket) stats() result {
	return result{
		Sent: s.sent.Load(), Checks: s.checks.Load(), Data: s.data.Load(), Filtered: s.filtered.Load(),
		Rejected: s.rejected.Load(), Overlap: s.overlaps.Load(), Bound: s.boundOnce.Load(),
		Closed: s.closed.Load(), Probes: s.probes.Load(),
	}
}

func family(ip netip.Addr) string {
	if ip.Is6() {
		return "udp6"
	}
	return "udp4"
}
