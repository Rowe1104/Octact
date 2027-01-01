//go:build !octact_native

package transport

import (
	"context"
	"net"

	"github.com/easytier/easytier/easytier-go/platform"
	"github.com/easytier/easytier/easytier-go/platform/netstd"
)

func (s meshSockets) LocalAddrForRemote(ctx context.Context, a *net.UDPAddr, o platform.SocketContext) (net.Addr, error) {
	if a == nil {
		return nil, net.ErrClosed
	}
	ip := a.AddrPort().Addr().Unmap()
	if s.network != nil && publicUnderlay(ip) && o.SocketMark == nil && o.NetNS == nil {
		if c, e := s.network.ListenPhysical(ctx, ip, 0); e == nil {
			defer c.Close()
			return c.LocalAddr(), nil
		}
	}
	return (netstd.ConnectorEnvironment{}).LocalAddrForRemote(ctx, a, o)
}
