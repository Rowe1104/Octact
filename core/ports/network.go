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
