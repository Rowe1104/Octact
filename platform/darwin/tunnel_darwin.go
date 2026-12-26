package main

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

var _ ports.TCP = platform{}

type exclusive struct{ *net.TCPListener }

func (l exclusive) Accept() (ports.Stream, error) { return l.AcceptTCP() }

func (platform) Listen(ctx context.Context, port uint16) (ports.Listener, error) {
	cfg := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var opt error
		err := raw.Control(func(fd uintptr) {
			// Go sets SO_REUSEADDR before Control. Undo it before bind.
			opt = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 0)
			if opt == nil {
				opt = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 0)
			}
		})
		if err != nil {
			return err
		}
		return opt
	}}
	ln, err := cfg.Listen(ctx, "tcp4", "127.0.0.1:"+strconv.Itoa(int(port)))
	if err != nil {
		return nil, err
	}
	return exclusive{ln.(*net.TCPListener)}, nil
}

func (platform) Dial(ctx context.Context, ep netip.AddrPort) (ports.Stream, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", ep.String())
	if err != nil {
		return nil, err
	}
	peer := c.RemoteAddr().(*net.TCPAddr).AddrPort()
	local := c.LocalAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()
	if peer.Addr().Unmap() != ep.Addr().Unmap() || peer.Port() != ep.Port() || !(local.IsPrivate() || local.IsLoopback() || netip.MustParsePrefix("100.64.0.0/10").Contains(local)) {
		c.Close()
		return nil, net.ErrClosed
	}
	return c.(*net.TCPConn), nil
}
