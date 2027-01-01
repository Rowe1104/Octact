//go:build !octact_native

package transport

import (
	"context"
	"encoding/binary"
	"net/netip"
	"time"

	et "github.com/easytier/easytier/easytier-go"

	"octact/core/internal/config"
)

// InboundPath samples the primary virtual listener's routing table only for
// display snapshots. Concurrent peers and file blocks share the five-second TTL.
func (s *MeshSupervisor) InboundPath(ctx context.Context, address string) string {
	const fallback = "easytier"
	ip, err := netip.ParseAddr(address)
	if err != nil || !ip.Is4() {
		return fallback
	}
	dst := binary.BigEndian.Uint32(ip.AsSlice())
	s.mu.Lock()
	m := s.primary
	if m == nil || m.node == nil {
		s.mu.Unlock()
		return fallback
	}
	if time.Now().After(m.routesUntil) {
		m.routesUntil = time.Now().Add(5 * time.Second)
		s.mu.Unlock()
		check, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		routes, err := m.node.ListRoute(check)
		cancel()
		paths := make(map[uint32]string)
		if err == nil {
			for _, route := range routes {
				id := route.GetIpv4Addr().GetAddress().GetAddr()
				if route.GetCost() == 1 {
					paths[id] = "easytier-p2p"
				} else if route.GetCost() > 1 {
					paths[id] = "easytier-relay"
				}
			}
		}
		s.mu.Lock()
		m.inboundRoutes = paths
	}
	path := m.inboundRoutes[dst]
	s.mu.Unlock()
	if path == "" {
		return fallback
	}
	return path
}

type relaySample struct {
	until   time.Time
	blocked bool
}

// Only the actual next hop of this destination can disqualify the data
// route. An avoid flag belonging to another neighbor or the endpoint itself
// must not veto a working direct link. EasyTier owns the forwarding table.
func nextRelay(routes []*et.Route, dst netip.Addr) (uint32, bool) {
	if !dst.Is4() {
		return 0, false
	}
	ip := dst.As4()
	for _, r := range routes {
		if r.GetIpv4Addr().GetAddress().GetAddr() != binary.BigEndian.Uint32(ip[:]) || r.GetCost() < 2 {
			continue
		}
		hop := r.GetNextHopPeerId()
		for _, relay := range routes {
			if hop != 0 && relay.GetPeerId() == hop && relay.GetCost() == 1 {
				flags := relay.GetFeatureFlag()
				return hop, flags.GetAvoidRelayData() || flags.GetDisableRelayData()
			}
		}
	}
	return 0, false
}

func relayLoss(peers []*et.PeerInfo, hop uint32) bool {
	known := false
	for _, peer := range peers {
		if peer.GetPeerId() != hop {
			continue
		}
		for _, c := range peer.GetConns() {
			if c.GetIsClosed() {
				continue
			}
			if c.GetStats() == nil || c.GetLossRate() < 0.25 {
				return false
			}
			known = true
		}
	}
	return known
}

// DataAvailable checks the cached route just before a data request. Cold
// meshes still need a first dial before their topology can be inspected.
func (s *MeshSupervisor) DataAvailable(ctx context.Context, h config.Host) bool {
	s.mu.Lock()
	m := s.clients[h.MeshName+"\x00"+h.MeshSecret]
	if h.MeshName == s.cfg.MeshName && h.MeshSecret == s.cfg.MeshSecret {
		m = s.primary
	}
	if m == nil || m.node == nil {
		s.mu.Unlock()
		return true
	}
	if sample, ok := m.health[h.MeshIP]; ok && time.Now().Before(sample.until) {
		s.mu.Unlock()
		return !sample.blocked
	}
	if m.health == nil {
		m.health = make(map[string]relaySample)
	}
	// Reserve a brief sampling window so simultaneous file blocks share work.
	m.health[h.MeshIP] = relaySample{until: time.Now().Add(time.Second)}
	m.clientConns++
	s.mu.Unlock()
	check, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	ip, _ := netip.ParseAddr(h.MeshIP)
	routes, _ := m.node.ListRoute(check)
	hop, blocked := nextRelay(routes, ip)
	if hop != 0 && !blocked {
		peers, _ := m.node.ListPeer(check)
		blocked = relayLoss(peers, hop)
	}
	s.mu.Lock()
	m.clientConns--
	m.health[h.MeshIP] = relaySample{until: time.Now().Add(5 * time.Second), blocked: blocked}
	s.mu.Unlock()
	return !blocked
}
