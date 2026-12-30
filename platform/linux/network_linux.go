package main

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"octact/core/ports"
)

var _ ports.Network = platform{}
var _ ports.RouteObserver = platform{}

// Ask the kernel for the resolved flow, including policy routing. A main
// table dump (used for selecting candidate sockets below) isn't sufficient.
func routeRequest(local, remote netip.AddrPort, udp bool) []byte {
	b := make([]byte, unix.NLMSG_HDRLEN+unix.SizeofRtMsg)
	binary.NativeEndian.PutUint16(b[4:], unix.RTM_GETROUTE)
	binary.NativeEndian.PutUint16(b[6:], unix.NLM_F_REQUEST)
	binary.NativeEndian.PutUint32(b[8:], 1)
	rt := b[unix.NLMSG_HDRLEN:]
	rt[0] = unix.AF_INET
	if local.Addr().Is6() {
		rt[0] = unix.AF_INET6
	}
	rt[1], rt[2] = byte(remote.Addr().BitLen()), byte(local.Addr().BitLen())
	attr := func(kind uint16, data []byte) {
		b = binary.NativeEndian.AppendUint16(b, uint16(4+len(data)))
		b = binary.NativeEndian.AppendUint16(b, kind)
		b = append(b, data...)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
	}
	proto := byte(unix.IPPROTO_TCP)
	if udp {
		proto = unix.IPPROTO_UDP
	}
	attr(unix.RTA_SRC, local.Addr().AsSlice())
	attr(unix.RTA_DST, remote.Addr().AsSlice())
	attr(unix.RTA_IP_PROTO, []byte{proto})
	attr(unix.RTA_SPORT, binary.BigEndian.AppendUint16(nil, local.Port()))
	attr(unix.RTA_DPORT, binary.BigEndian.AppendUint16(nil, remote.Port()))
	binary.NativeEndian.PutUint32(b, uint32(len(b)))
	return b
}

func resolvedRoute(local, remote netip.AddrPort, udp bool) (int, netip.Addr) {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, unix.NETLINK_ROUTE)
	if err != nil {
		return 0, netip.Addr{}
	}
	defer unix.Close(fd)
	req := routeRequest(local, remote, udp)
	if unix.Sendto(fd, req, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}) != nil {
		return 0, netip.Addr{}
	}
	var buf [8192]byte
	n, _, flags, from, err := unix.Recvmsg(fd, buf[:], nil, 0)
	sender, ok := from.(*unix.SockaddrNetlink)
	if err != nil || !ok || sender.Pid != 0 || flags&unix.MSG_TRUNC != 0 {
		return 0, netip.Addr{}
	}
	msgs, err := syscall.ParseNetlinkMessage(buf[:n])
	if err != nil || len(msgs) != 1 {
		return 0, netip.Addr{}
	}
	m := msgs[0]
	if m.Header.Seq != 1 || m.Header.Type != unix.RTM_NEWROUTE || len(m.Data) < unix.SizeofRtMsg ||
		m.Data[0] != req[unix.NLMSG_HDRLEN] || m.Data[7] != unix.RTN_UNICAST {
		return 0, netip.Addr{}
	}
	attrs, err := syscall.ParseNetlinkRouteAttr(&m)
	if err != nil {
		return 0, netip.Addr{}
	}
	var index int
	hop := netip.IPv4Unspecified()
	if remote.Addr().Is6() {
		hop = netip.IPv6Unspecified()
	}
	for _, a := range attrs {
		switch a.Attr.Type {
		case unix.RTA_OIF:
			if len(a.Value) == 4 {
				index = int(binary.NativeEndian.Uint32(a.Value))
			}
		case unix.RTA_GATEWAY:
			hop, _ = netip.AddrFromSlice(a.Value)
		case unix.RTA_VIA, unix.RTA_MULTIPATH, unix.RTA_ENCAP, 30: // RTA_NH_ID
			return 0, netip.Addr{}
		}
	}
	return index, hop
}

func (platform) PhysicalRoute(local, remote netip.AddrPort, udp bool) (netip.Prefix, netip.Addr) {
	index, hop := resolvedRoute(local, remote, udp)
	if index == 0 {
		return netip.Prefix{}, netip.Addr{}
	}
	dev, err := net.InterfaceByIndex(index)
	if err != nil || dev.Flags&(net.FlagUp|net.FlagBroadcast|net.FlagLoopback|net.FlagPointToPoint) != net.FlagUp|net.FlagBroadcast {
		return netip.Prefix{}, netip.Addr{}
	}
	// Bridges, veth, VLAN and tunnel devices lack a hardware device.
	driver, err := os.Readlink(filepath.Join("/sys/class/net", dev.Name, "device/driver"))
	if err != nil || strings.Contains(driver, "virtio") || strings.Contains(driver, "vmbus") ||
		strings.Contains(driver, "xen") || strings.Contains(driver, "vmxnet") {
		return netip.Prefix{}, netip.Addr{}
	}
	addrs, err := dev.Addrs()
	if err == nil {
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err == nil && p.Addr() == local.Addr() {
				return p, hop
			}
		}
	}
	return netip.Prefix{}, netip.Addr{}
}

type outbound struct {
	device string
	source netip.Addr
}

func selectOutbound(dst netip.Addr) (outbound, error) {
	family := unix.AF_INET
	if dst.Is6() {
		family = unix.AF_INET6
	}
	// Do not synthesize a route if policy routing removed the main
	// table from the lookup chain. The kernel evaluates all selectors.
	rules, err := syscall.NetlinkRIB(unix.RTM_GETRULE, family)
	if err != nil {
		return outbound{}, err
	}
	entries, err := syscall.ParseNetlinkMessage(rules)
	if err != nil {
		return outbound{}, err
	}
	main := false
	for _, entry := range entries {
		// fib_rule_hdr.table and action are the fifth and eighth bytes.
		if entry.Header.Type == unix.RTM_NEWRULE && len(entry.Data) >= 12 && entry.Data[4] == unix.RT_TABLE_MAIN && entry.Data[7] == unix.FR_ACT_TO_TBL {
			main = true
			break
		}
	}
	if !main {
		return outbound{}, net.ErrClosed
	}
	rib, err := syscall.NetlinkRIB(unix.RTM_GETROUTE, family)
	if err != nil {
		return outbound{}, err
	}
	msgs, err := syscall.ParseNetlinkMessage(rib)
	if err != nil {
		return outbound{}, err
	}
	var out outbound
	var best uint32
	for _, m := range msgs {
		// Only consider main-table unicast default routes. The kernel still
		// applies the current policy rules when the bound socket sends.
		if m.Header.Type != unix.RTM_NEWROUTE || len(m.Data) < unix.SizeofRtMsg || m.Data[1] != 0 || m.Data[4] != unix.RT_TABLE_MAIN || m.Data[7] != unix.RTN_UNICAST {
			continue
		}
		attrs, err := syscall.ParseNetlinkRouteAttr(&m)
		if err != nil {
			continue
		}
		var index, metric uint32
		for _, a := range attrs {
			if len(a.Value) < 4 {
				continue
			}
			switch a.Attr.Type {
			case unix.RTA_OIF:
				index = binary.NativeEndian.Uint32(a.Value)
			case unix.RTA_PRIORITY:
				metric = binary.NativeEndian.Uint32(a.Value)
			}
		}
		if index == 0 || out.device != "" && metric >= best {
			continue
		}
		dev, e := net.InterfaceByIndex(int(index))
		if e != nil || dev.Flags&net.FlagUp == 0 || dev.Flags&net.FlagLoopback != 0 {
			continue
		}
		if _, e = os.Stat("/sys/class/net/" + dev.Name + "/device"); e != nil {
			continue
		}
		addrs, e := dev.Addrs()
		if e != nil {
			continue
		}
		for _, a := range addrs {
			prefix, e := netip.ParsePrefix(a.String())
			ip := prefix.Addr().Unmap()
			if e == nil && ip.IsGlobalUnicast() && ip.Is4() == dst.Is4() && !(ip.Is6() && ip.IsPrivate()) {
				out = outbound{dev.Name, ip}
				best = metric
				break
			}
		}
	}
	if out.device == "" {
		return out, net.ErrClosed
	}
	return out, nil
}

func (o outbound) control(_, _ string, c syscall.RawConn) error {
	var err error
	if e := c.Control(func(fd uintptr) {
		err = unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, o.device)
	}); e != nil {
		return e
	}
	return err
}

func (platform) DialPhysical(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
	o, e := selectOutbound(dst.Addr())
	if e != nil {
		return nil, e
	}
	d := net.Dialer{Control: o.control, LocalAddr: &net.TCPAddr{IP: o.source.AsSlice()}}
	return d.DialContext(ctx, "tcp", dst.String())
}

func (platform) ListenPhysical(ctx context.Context, dst netip.Addr, port uint16) (*net.UDPConn, error) {
	o, e := selectOutbound(dst)
	if e != nil {
		return nil, e
	}
	lc := net.ListenConfig{Control: o.control}
	c, e := lc.ListenPacket(ctx, "udp", netip.AddrPortFrom(o.source, port).String())
	if e != nil {
		return nil, e
	}
	return c.(*net.UDPConn), nil
}

func (platform) WatchNetwork(ctx context.Context, changed func()) error {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, unix.NETLINK_ROUTE)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	const groups = unix.RTMGRP_LINK | unix.RTMGRP_IPV4_IFADDR | unix.RTMGRP_IPV6_IFADDR | unix.RTMGRP_IPV4_ROUTE | unix.RTMGRP_IPV6_ROUTE | unix.RTMGRP_IPV4_RULE | 1<<(unix.RTNLGRP_IPV6_RULE-1)
	if err = unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK, Groups: groups}); err != nil {
		return err
	}
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	buf := make([]byte, 32768)
	for ctx.Err() == nil {
		n, e := unix.Poll(fds, 400)
		if errors.Is(e, unix.EINTR) || n == 0 && e == nil {
			continue
		}
		if e != nil {
			return e
		}
		_, from, e := unix.Recvfrom(fd, buf, 0)
		if errors.Is(e, unix.ENOBUFS) {
			changed()
			continue
		}
		if errors.Is(e, unix.EAGAIN) || errors.Is(e, unix.EINTR) {
			continue
		}
		if e != nil {
			return e
		}
		if nl, ok := from.(*unix.SockaddrNetlink); ok && nl.Pid == 0 {
			changed()
		}
	}
	return ctx.Err()
}
