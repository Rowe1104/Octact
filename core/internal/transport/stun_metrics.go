//go:build octact_easytier

package transport

import (
	"encoding/binary"
	"net"
	"sync"
	"time"

	"github.com/easytier/easytier/easytier-go/platform"
)

// Observe existing traffic only. Keep at most 128 transient transaction IDs,
// never endpoints or mapped address values. Expiry is a measurement window,
// not a change to the guest's own STUN retransmission policy.
type bindingStats struct {
	mu                           sync.Mutex
	pending                      map[[12]byte]time.Time
	requests, responses, expired int64
}

func (s *bindingStats) sweep(now time.Time) {
	for id, until := range s.pending {
		if !now.Before(until) {
			delete(s.pending, id)
			s.expired++
		}
	}
}
func (s *bindingStats) counts(now time.Time) (int64, int64, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep(now)
	return s.requests, s.responses, s.expired
}
func stunBinding(b []byte, response bool) bool {
	if len(b) < 20 || binary.BigEndian.Uint32(b[4:8]) != 0x2112a442 || int(binary.BigEndian.Uint16(b[2:4])) != len(b)-20 || len(b)%4 != 0 {
		return false
	}
	kind := binary.BigEndian.Uint16(b)
	if !response {
		return kind == 1
	}
	if kind != 0x0101 {
		return false
	}
	found := false
	for rest := b[20:]; len(rest) > 0; {
		if len(rest) < 4 {
			return false
		}
		size := int(binary.BigEndian.Uint16(rest[2:4]))
		padded := 4 + ((size + 3) &^ 3)
		if padded > len(rest) {
			return false
		}
		attr := binary.BigEndian.Uint16(rest)
		if (attr == 0x20 || attr == 1) && size == 8 && rest[5] == 1 {
			found = true
		}
		rest = rest[padded:]
	}
	return found
}
func (s *bindingStats) record(b []byte, response bool, now time.Time) {
	id := [12]byte(b[8:20])
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep(now)
	_, ok := s.pending[id]
	if response {
		if ok {
			delete(s.pending, id)
			s.responses++
		}
		return
	}
	if !ok && len(s.pending) < 128 {
		if s.pending == nil {
			s.pending = make(map[[12]byte]time.Time)
		}
		s.pending[id] = now.Add(4 * time.Second)
		s.requests++
	}
}

type observedUDP struct {
	net.PacketConn
	events  *events
	purpose platform.UDPBindPurpose
}

func (c *observedUDP) WriteTo(b []byte, a net.Addr) (int, error) {
	addr, ok := a.(*net.UDPAddr)
	binding := ok && addr.Port == 3478 && stunBinding(b, false)
	if ok && !publicUnderlay(addr.AddrPort().Addr().Unmap()) {
		c.events.blocked.Add(1)
		return 0, net.ErrClosed
	}
	if binding {
		c.events.stun.record(b, false, time.Now())
	}
	n, err := c.PacketConn.WriteTo(b, a)
	if binding && err != nil {
		stats := &c.events.stun
		stats.mu.Lock()
		id := [12]byte(b[8:20])
		if _, ok := stats.pending[id]; ok {
			delete(stats.pending, id)
			stats.requests--
		}
		stats.mu.Unlock()
	}
	if !binding && err == nil && (c.purpose == platform.UDPBindHolePunchCandidate || c.purpose == platform.UDPBindHolePunchControl) {
		c.events.punch.Add(1)
	}
	return n, err
}
func (c *observedUDP) ReadFrom(b []byte) (int, net.Addr, error) {
	n, a, e := c.PacketConn.ReadFrom(b)
	if n > 0 && stunBinding(b[:n], true) {
		c.events.stun.record(b[:n], true, time.Now())
	}
	return n, a, e
}
