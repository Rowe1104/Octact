package main

import (
	"context"
	"errors"
	"math/bits"
	"net"
	"net/netip"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"octact/core/ports"
)

var _ ports.Network = platform{}
var _ ports.RouteObserver = platform{}
var bestRoute2 = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetBestRoute2")

type outbound struct {
	source netip.Addr
	index  uint32
}

func socketAddress(ip netip.Addr) windows.RawSockaddrInet6 {
	var a windows.RawSockaddrInet6
	if ip.Is4() {
		v := (*windows.RawSockaddrInet4)(unsafe.Pointer(&a))
		v.Family = windows.AF_INET
		v.Addr = ip.As4()
	} else {
		a.Family = windows.AF_INET6
		a.Addr = ip.As16()
	}
	return a
}

func routeIP(a *windows.RawSockaddrInet) netip.Addr {
	switch a.Family {
	case windows.AF_INET:
		return netip.AddrFrom4((*windows.RawSockaddrInet4)(unsafe.Pointer(a)).Addr)
	case windows.AF_INET6:
		return netip.AddrFrom16((*windows.RawSockaddrInet6)(unsafe.Pointer(a)).Addr)
	}
	return netip.Addr{}
}

func physicalLink(link *windows.MibIfRow2) bool {
	// HardwareInterface set, FilterInterface and EndPointInterface clear.
	return link.InterfaceAndOperStatusFlags&0x83 == 1 && link.OperStatus == windows.IfOperStatusUp &&
		(link.Type == 6 || link.Type == 71) // Ethernet or 802.11
}

func (platform) PhysicalRoute(local, remote netip.AddrPort, _ bool) (netip.Prefix, netip.Addr) {
	// Unlike selectOutbound, do not force a physical interface. A VPN
	// winning the normal route lookup must not look like a physical path.
	src, dst := socketAddress(local.Addr()), socketAddress(remote.Addr())
	var route windows.MibIpForwardRow2
	var best windows.RawSockaddrInet
	rc, _, _ := bestRoute2.Call(0, 0, 0, uintptr(unsafe.Pointer(&dst)), 0, uintptr(unsafe.Pointer(&route)), uintptr(unsafe.Pointer(&best)))
	if rc != 0 || route.InterfaceIndex == 0 || route.Loopback != 0 || routeIP(&best) != local.Addr() {
		return netip.Prefix{}, netip.Addr{}
	}
	link := windows.MibIfRow2{InterfaceLuid: route.InterfaceLuid}
	addr := windows.MibUnicastIpAddressRow{InterfaceLuid: route.InterfaceLuid, Address: src}
	if windows.GetIfEntry2Ex(windows.MibIfEntryNormal, &link) != nil || !physicalLink(&link) ||
		windows.GetUnicastIpAddressEntry(&addr) != nil || addr.DadState != windows.IpDadStatePreferred {
		return netip.Prefix{}, netip.Addr{}
	}
	return netip.PrefixFrom(local.Addr(), int(addr.OnLinkPrefixLength)), routeIP(&route.NextHop)
}

func selectOutbound(dst netip.Addr) (outbound, error) {
	if !dst.IsValid() {
		return outbound{}, net.InvalidAddrError("destination")
	}
	target := socketAddress(dst)
	n := uint32(32 << 10)
	var buf []byte
	var head *windows.IpAdapterAddresses
	for {
		if n > 4<<20 {
			return outbound{}, net.ErrClosed
		}
		buf = make([]byte, n)
		head = (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(uint32(target.Family), windows.GAA_FLAG_INCLUDE_GATEWAYS, 0, head, &n)
		if errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			continue
		}
		if err != nil {
			return outbound{}, err
		}
		break
	}
	var choice outbound
	var cost uint64
	for p := head; p != nil; p = p.Next {
		// Only hardware-like links with an explicit gateway. Never select a
		// tunnel by guessing from its localized name.
		if p.OperStatus != 1 || p.FirstGatewayAddress == nil || (p.IfType != 6 && p.IfType != 71 && p.IfType != 243 && p.IfType != 244) {
			continue
		}
		idx := p.IfIndex
		if dst.Is6() {
			idx = p.Ipv6IfIndex
		}
		if idx == 0 {
			continue
		}
		link := windows.MibIfRow2{InterfaceIndex: idx}
		if windows.GetIfEntry2Ex(windows.MibIfEntryNormal, &link) != nil || link.InterfaceAndOperStatusFlags&1 == 0 {
			continue
		}
		row := windows.MibIpInterfaceRow{Family: target.Family, InterfaceIndex: idx}
		if windows.GetIpInterfaceEntry(&row) != nil || row.Connected == 0 || row.DisableDefaultRoutes != 0 {
			continue
		}
		for u := p.FirstUnicastAddress; u != nil; u = u.Next {
			ip, ok := netip.AddrFromSlice(u.Address.IP())
			ip = ip.Unmap()
			if !ok || ip.Is4() != dst.Is4() || !ip.IsGlobalUnicast() || (ip.Is6() && ip.IsPrivate()) || u.DadState != 4 {
				continue
			}
			src := socketAddress(ip)
			var route windows.MibIpForwardRow2
			var best windows.RawSockaddrInet6
			rc, _, _ := bestRoute2.Call(0, uintptr(idx), uintptr(unsafe.Pointer(&src)), uintptr(unsafe.Pointer(&target)), 0, uintptr(unsafe.Pointer(&route)), uintptr(unsafe.Pointer(&best)))
			score := uint64(route.Metric) + uint64(row.Metric)
			if rc == 0 && route.InterfaceIndex == idx && (choice.index == 0 || score < cost) {
				choice = outbound{ip, idx}
				cost = score
			}
		}
	}
	runtime.KeepAlive(buf)
	if choice.index == 0 {
		return choice, net.ErrClosed
	}
	return choice, nil
}

func (o outbound) control(_, _ string, c syscall.RawConn) error {
	level, idx := windows.IPPROTO_IPV6, o.index
	if o.source.Is4() {
		level = windows.IPPROTO_IP
		idx = bits.ReverseBytes32(idx)
	}
	var err error
	if e := c.Control(func(fd uintptr) {
		const unicastIF = 31
		err = windows.SetsockoptInt(windows.Handle(fd), level, unicastIF, int(idx))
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
	c, e := lc.ListenPacket(ctx, "udp", net.JoinHostPort(o.source.String(), strconv.Itoa(int(port))))
	if e != nil {
		return nil, e
	}
	return c.(*net.UDPConn), nil
}

// Windows never releases callback thunks. Use one static thunk and retain
// no Go pointers in the OS. Notifications are coalesced by the engine.
var subscribers sync.Map
var notifyNetwork = windows.NewCallback(func(_, _, _ uintptr) uintptr {
	subscribers.Range(func(_, f any) bool { f.(func())(); return true })
	return 0
})

func (platform) WatchNetwork(ctx context.Context, changed func()) error {
	var route, addr windows.Handle
	subscribers.Store(&route, changed)
	defer subscribers.Delete(&route)
	if e := windows.NotifyRouteChange2(0, notifyNetwork, nil, false, &route); e != nil {
		return e
	}
	defer windows.CancelMibChangeNotify2(route)
	if e := windows.NotifyUnicastIpAddressChange(0, notifyNetwork, nil, false, &addr); e != nil {
		return e
	}
	defer windows.CancelMibChangeNotify2(addr)
	<-ctx.Done()
	return ctx.Err()
}

// watchSourceChanges subscribes before the first address snapshot. Reuse
// the process-wide callback thunk and unregister outside the callback.
func watchSourceChanges(changed func()) (func() error, error) {
	var handles []windows.Handle
	subscribers.Store(&handles, changed)
	stop := func() error {
		subscribers.Delete(&handles)
		var err error
		for _, h := range handles {
			err = errors.Join(err, windows.CancelMibChangeNotify2(h))
		}
		return err
	}
	for _, register := range []func(uint16, uintptr, unsafe.Pointer, bool, *windows.Handle) error{
		windows.NotifyIpInterfaceChange, windows.NotifyUnicastIpAddressChange,
	} {
		var h windows.Handle
		if err := register(windows.AF_UNSPEC, notifyNetwork, nil, false, &h); err != nil {
			return nil, errors.Join(err, stop())
		}
		handles = append(handles, h)
	}
	return sync.OnceValue(stop), nil
}

func activeSource(index int, local netip.Prefix) bool {
	if index <= 0 || !local.IsValid() {
		return false
	}
	link := windows.MibIfRow2{InterfaceIndex: uint32(index)}
	if windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &link) != nil ||
		link.OperStatus != windows.IfOperStatusUp || link.AdminStatus != 1 ||
		link.Type == windows.IF_TYPE_SOFTWARE_LOOPBACK || link.InterfaceLuid == 0 {
		return false
	}
	addr := windows.MibUnicastIpAddressRow{InterfaceLuid: link.InterfaceLuid, Address: socketAddress(local.Addr())}
	return windows.GetUnicastIpAddressEntry(&addr) == nil &&
		addr.DadState == windows.IpDadStatePreferred && addr.SkipAsSource == 0 &&
		int(addr.OnLinkPrefixLength) == local.Bits()
}
