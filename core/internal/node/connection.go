package node

import (
	"crypto/tls"
	"net"
	"net/netip"
	"time"

	"octact/core/ports"
)

type connectionInfo struct {
	NetworkScope      string `json:"network_scope,omitempty"`
	TransportProtocol string `json:"transport_protocol,omitempty"`
}

// One sample per GotConn, including pool reuse and transparent HTTP retries.
// Nothing is cached on the host, the peer client or the QUIC session.
type connectionSample struct {
	protocol      string
	epoch         uint64
	started       time.Time
	scope         <-chan string
	stream        *directStream
	local, remote netip.AddrPort
}

func (e *Engine) observeConnection(path peerPath, conn net.Conn) connectionSample {
	s := connectionSample{protocol: "unknown", epoch: e.routeEpoch.Load(), started: time.Now()}
	switch c := conn.(type) {
	case *directStream:
		if path != direct || c.session == nil || c.session.Context().Err() != nil {
			return s
		}
		s.protocol, s.stream = "quic", c
	case *tls.Conn:
		_, localTCP := c.LocalAddr().(*net.TCPAddr)
		_, remoteTCP := c.RemoteAddr().(*net.TCPAddr)
		if path == direct || !localTCP || !remoteTCP {
			return s
		}
		s.protocol = "tcp"
		if path == mesh {
			// The authenticated stream uses virtual TCP. Its addresses
			// say nothing about EasyTier's underlying links.
			return s
		}
	default:
		return s
	}
	n, ok := e.native.(ports.RouteObserver)
	if !ok {
		return s
	}
	s.local, s.remote = socketEndpoints(conn)
	local, remote := s.local, s.remote
	if !usableIP(local.Addr()) || !usableIP(remote.Addr()) || local.Addr().BitLen() != remote.Addr().BitLen() ||
		local.Addr() == remote.Addr() || local.Port() == 0 || remote.Port() == 0 {
		return s
	}
	// Overlap local OS inspection with the status exchange. A saturated
	// observer or late result never holds up a request or a fallback.
	select {
	case e.routeSlots <- struct{}{}:
		done := make(chan string, 1)
		s.scope = done
		go func() {
			defer func() { <-e.routeSlots }()
			prefix, hop := n.PhysicalRoute(local, remote, path == direct)
			done <- routeScope(local.Addr(), remote.Addr(), prefix, hop)
		}()
	default:
	}
	return s
}

func socketEndpoints(c net.Conn) (netip.AddrPort, netip.AddrPort) {
	endpoint := func(a net.Addr) netip.AddrPort {
		p, _ := netip.ParseAddrPort(a.String())
		return netip.AddrPortFrom(p.Addr().Unmap(), p.Port())
	}
	return endpoint(c.LocalAddr()), endpoint(c.RemoteAddr())
}

func (s connectionSample) result(pc *peerClient) connectionInfo {
	info := connectionInfo{"unknown", "unknown"}
	if s.protocol == "" || pc.dialCtx != nil && pc.dialCtx.Err() != nil || pc.engine.routeEpoch.Load() != s.epoch {
		return info
	}
	if s.stream != nil {
		pc.mu.Lock()
		current := pc.session != nil && pc.session.conn == s.stream.session
		pc.mu.Unlock()
		if !current || s.stream.session.Context().Err() != nil {
			return info
		}
		if s.scope != nil {
			if l, r := socketEndpoints(s.stream); l != s.local || r != s.remote {
				return info
			}
		}
	}
	info.TransportProtocol = s.protocol
	if time.Since(s.started) < 3*time.Second {
		select {
		case info.NetworkScope = <-s.scope:
		default:
		}
	}
	return info
}

// Exclude shared, documentation, benchmarking, transition and reserved
// addresses. A physical private/ULA link may still be on-link.
var globalIPv6 = netip.MustParsePrefix("2000::/3")
var specialNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

func usableIP(ip netip.Addr) bool {
	if !ip.IsGlobalUnicast() || ip.Zone() != "" || ip.Is6() && !ip.IsPrivate() && !globalIPv6.Contains(ip) {
		return false
	}
	for _, prefix := range specialNetworks {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func routeScope(local, remote netip.Addr, source netip.Prefix, hop netip.Addr) string {
	if source.Bits() <= 0 || source.Addr() != local || hop.BitLen() != remote.BitLen() {
		return "unknown"
	}
	if hop.IsUnspecified() && source.Contains(remote) {
		return "lan"
	}
	if !source.Contains(remote) && !remote.IsPrivate() && hop != remote && hop != local &&
		(source.Contains(hop) && usableIP(hop) || hop.Is6() && hop.IsLinkLocalUnicast()) {
		return "wan"
	}
	return "unknown"
}
