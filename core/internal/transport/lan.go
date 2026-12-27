package transport

import (
	"encoding/binary"
	"net"
	"net/netip"
	"slices"
	"strings"
)

type LANHost interface {
	LANPhysical(int, string) bool
	LANDirect(int, netip.Addr) bool
}
type lanLink struct {
	netip.Prefix
	index int
}

func physical(host LANHost, iface net.Interface) bool {
	if host == nil || iface.Flags&net.FlagUp == 0 || iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 || iface.Flags&net.FlagBroadcast == 0 || len(iface.HardwareAddr) != 6 {
		return false
	}
	name := strings.ToLower(iface.Name)
	for _, s := range []string{"vpn", "easytier", "tailscale", "wireguard", "zerotier", "virtual", "vethernet", "vmware", "vbox", "docker", "wintun", "tap-", "utun"} {
		if strings.Contains(name, s) {
			return false
		}
	}
	return host.LANPhysical(iface.Index, iface.Name)
}

// lanPrefixes is local-only. Never discover neighbors or send a probe.
func lanPrefixes(host LANHost) []lanLink {
	var result []lanLink
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		if !physical(host, iface) {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			prefix, e := netip.ParsePrefix(a.String())
			if e == nil && prefix.Addr().IsPrivate() && !prefix.Addr().Is4In6() {
				result = append(result, lanLink{prefix, iface.Index})
			}
		}
	}
	return result
}

// LANSockets binds individual addresses, never a wildcard. Prefer IPv4,
// while reserving a slot for ULA on dual-stack machines.
func LANSockets(host LANHost) []net.Listener {
	var result []net.Listener
	prefixes := lanPrefixes(host)
	slices.SortStableFunc(prefixes, func(a, b lanLink) int {
		if a.Addr().Is4() != b.Addr().Is4() {
			return a.Addr().BitLen() - b.Addr().BitLen()
		}
		return 0
	})
	if len(prefixes) > 4 && prefixes[3].Addr().Is4() && prefixes[len(prefixes)-1].Addr().Is6() {
		for i, p := range prefixes {
			if p.Addr().Is6() {
				prefixes[3], prefixes[i] = p, prefixes[3]
				break
			}
		}
	}
	for _, prefix := range prefixes {
		l, e := net.ListenTCP("tcp", net.TCPAddrFromAddrPort(netip.AddrPortFrom(prefix.Addr(), 0)))
		if e == nil {
			result = append(result, &lanListener{l, host})
		}
		if len(result) == 4 {
			break
		}
	}
	return result
}

type lanListener struct {
	net.Listener
	host LANHost
}

func (l *lanListener) Accept() (net.Conn, error) {
	for {
		c, e := l.Listener.Accept()
		if e != nil {
			return nil, e
		}
		local := c.LocalAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()
		remote := c.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()
		if validPath(l.host, lanPrefixes(l.host), local, remote) {
			return c, nil
		}
		c.Close()
	}
}

// A UDP connect asks the OS to select a source without sending a packet.
// Require both the selected local address and a matching gateway-free route.
func lanSource(host LANHost, remote netip.Addr) (netip.Addr, bool) {
	links := lanPrefixes(host)
	if !slices.ContainsFunc(links, func(link lanLink) bool { return link.Contains(remote) }) {
		return netip.Addr{}, false
	}
	socket, e := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(remote, 1)))
	if e != nil {
		return netip.Addr{}, false
	}
	defer socket.Close()
	local := socket.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
	return local, validPath(host, links, local, remote)
}

func validPath(host LANHost, links []lanLink, local, remote netip.Addr) bool {
	for _, link := range links {
		if link.Addr() == local && onLink(remote, []netip.Prefix{link.Prefix}) && (local == remote || host.LANDirect(link.index, remote)) {
			return true
		}
	}
	return false
}

func onLink(ip netip.Addr, prefixes []netip.Prefix) bool {
	if !ip.IsPrivate() {
		return false
	}
	for _, p := range prefixes {
		if !p.Contains(ip) {
			continue
		}
		if ip.Is4() && p.Bits() < 31 {
			bits := binary.BigEndian.Uint32(ip.AsSlice())
			mask := uint32(1)<<(32-p.Bits()) - 1
			if bits&mask == 0 || bits&mask == mask {
				continue
			}
		}
		return true
	}
	return false
}
