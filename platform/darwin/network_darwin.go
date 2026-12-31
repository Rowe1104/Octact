//go:build arm64 && !ios

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/sys/unix"
)

var errLAN = errors.New("ERR_INVALID_CONFIG")

type link struct {
	index  int
	prefix netip.Prefix
}

// Only the explicitly bound IPv4 network is eligible. Loopback forms an
// isolated local-only network and never accepts or dials a LAN address.
func localLink(ip netip.Addr) (link, error) {
	loopback := ip == netip.MustParseAddr("127.0.0.1")
	if !loopback && (!ip.Is4() || !ip.IsPrivate()) {
		return link{}, errLAN
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return link{}, err
	}
	for _, iface := range ifaces {
		const required = net.FlagUp | net.FlagRunning
		if iface.Flags&required != required || iface.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		if (iface.Flags&net.FlagLoopback != 0) != loopback || !loopback && iface.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addresses {
			p, err := netip.ParsePrefix(addr.String())
			if err == nil && p.Addr() == ip && (loopback || p.Bits() > 0 && p.Bits() <= 30) {
				return link{index: iface.Index, prefix: p}, nil
			}
		}
	}
	return link{}, errLAN
}

func (l link) allows(peer netip.AddrPort) bool {
	ip := peer.Addr()
	if peer.Port() == 0 || !l.prefix.Contains(ip) {
		return false
	}
	if l.prefix.Addr().IsLoopback() {
		return ip == l.prefix.Addr()
	}
	if !ip.IsPrivate() || ip == l.prefix.Addr() {
		return false
	}
	// Neither the network nor the directed broadcast is a host.
	b := ip.As4()
	mask := ^uint32(0) >> l.prefix.Bits()
	host := binary.BigEndian.Uint32(b[:]) & mask
	return host != 0 && host != mask
}

// Pin both ends to the selected interface. Do not fall back to a gateway
// or the system default route when the link disappears.
func (l link) control(_, _ string, raw syscall.RawConn) error {
	var optErr error
	err := raw.Control(func(fd uintptr) {
		optErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, l.index)
		if optErr == nil {
			optErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_DONTROUTE, 1)
		}
	})
	return errors.Join(err, optErr)
}

type lanListener struct {
	net.Listener
	link
}

func (ln lanListener) Accept() (net.Conn, error) {
	for {
		c, err := ln.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if ln.allows(c.RemoteAddr().(*net.TCPAddr).AddrPort()) {
			if current, err := localLink(ln.prefix.Addr()); err == nil && current == ln.link {
				return c, nil
			}
		}
		c.Close()
	}
}

func (platform) LANSource(configured string) (string, error) {
	addr, err := netip.ParseAddrPort(configured)
	if err != nil {
		return "", errLAN
	}
	if _, err = localLink(addr.Addr()); err != nil {
		return "", errLAN
	}
	return netip.AddrPortFrom(addr.Addr(), 0).String(), nil
}

func (h platform) ListenLAN(ctx context.Context, configured string) (net.Listener, error) {
	if h.listen != "" {
		configured = h.listen
	}
	addr, err := netip.ParseAddrPort(configured)
	if err != nil {
		return nil, errLAN
	}
	l, err := localLink(addr.Addr())
	if err != nil {
		return nil, err
	}
	cfg := net.ListenConfig{Control: l.control}
	ln, err := cfg.Listen(ctx, "tcp4", addr.String())
	if err != nil {
		return nil, err
	}
	return lanListener{ln, l}, nil
}

func (platform) DialLAN(ctx context.Context, local, remote string) (net.Conn, error) {
	from, err := netip.ParseAddrPort(local)
	if err != nil {
		return nil, errLAN
	}
	to, err := netip.ParseAddrPort(remote)
	if err != nil {
		return nil, errLAN
	}
	l, err := localLink(from.Addr())
	if err != nil || !l.allows(to) {
		return nil, errLAN
	}
	d := net.Dialer{
		LocalAddr: net.TCPAddrFromAddrPort(netip.AddrPortFrom(from.Addr(), 0)),
		Control:   l.control,
	}
	return d.DialContext(ctx, "tcp4", to.String())
}
