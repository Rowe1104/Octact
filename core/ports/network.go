package ports

import (
	"context"
	"net"
	"net/netip"
)

// LANOnly supplies the entire TCP boundary for nodes without discovery,
// mesh or direct upgrades. ListenLAN must bind one explicit address and
// restrict accepted peers. DialLAN must check the destination on every dial,
// including previously saved hosts, without name resolution.
type LANOnly interface {
	// LANSource validates an outbound-only local endpoint without binding a listener.
	LANSource(configured string) (string, error)
	ListenLAN(context.Context, string) (net.Listener, error)
	DialLAN(ctx context.Context, local, remote string) (net.Conn, error)
}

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
