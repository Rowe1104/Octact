package ports

import (
	"context"
	"net"
	"net/netip"
)

// Network is an optional, unprivileged per-socket capability. Callers must
// keep system resolution and platform-bound public addresses separate.
type Network interface {
	DialPhysical(context.Context, netip.AddrPort) (net.Conn, error)
	ListenPhysical(context.Context, netip.Addr, uint16) (*net.UDPConn, error)
	WatchNetwork(context.Context, func()) error
}

// RouteObserver inspects the kernel's route for an existing socket without
// sending traffic. Return the actual source with its interface prefix and the
// next hop (unspecified for on-link). Zero values mean insufficient evidence,
// including a virtual interface or a source/interface mismatch.
type RouteObserver interface {
	PhysicalRoute(local, remote netip.AddrPort, udp bool) (netip.Prefix, netip.Addr)
}
