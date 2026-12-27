package main

import (
	"net/netip"
	"strconv"
	"strings"
	"syscall"
)

func (platform) LANPhysical(index int, name string) bool {
	if !strings.HasPrefix(name, "en") {
		return false
	}
	n, e := strconv.ParseUint(name[2:], 10, 16)
	return e == nil && name == "en"+strconv.FormatUint(n, 10)
}

// The common layer also checks the source selected by the kernel.
// Require a link-layer route on the same Ethernet/Wi-Fi interface.
func (platform) LANDirect(index int, remote netip.Addr) bool {
	if !remote.IsPrivate() || index <= 0 {
		return false
	}
	// RouteRIB's last parameter is not the address family. Filter the
	// returned tables by destination family below.
	b, e := syscall.RouteRIB(syscall.NET_RT_DUMP, 0)
	if e != nil {
		return false
	}
	msgs, e := syscall.ParseRoutingMessage(b)
	if e != nil {
		return false
	}
	best := -1
	direct := false
	for _, msg := range msgs {
		r, ok := msg.(*syscall.RouteMessage)
		if !ok || r.Header.Flags&syscall.RTF_UP == 0 {
			continue
		}
		addrs, e := syscall.ParseRoutingSockaddr(r)
		if e != nil || len(addrs) <= syscall.RTAX_NETMASK {
			continue
		}
		addr := func(a syscall.Sockaddr) netip.Addr {
			switch x := a.(type) {
			case *syscall.SockaddrInet4:
				return netip.AddrFrom4(x.Addr)
			case *syscall.SockaddrInet6:
				return netip.AddrFrom16(x.Addr)
			}
			return netip.Addr{}
		}
		dst := addr(addrs[syscall.RTAX_DST])
		if !dst.IsValid() || dst.BitLen() != remote.BitLen() {
			continue
		}
		bits := 0
		if r.Header.Flags&syscall.RTF_HOST != 0 {
			bits = remote.BitLen()
		} else {
			for _, v := range addr(addrs[syscall.RTAX_NETMASK]).AsSlice() {
				for v != 0 {
					bits++
					v &= v - 1
				}
			}
		}
		if bits < best || !netip.PrefixFrom(dst, bits).Contains(remote) {
			continue
		}
		allowed := int(r.Header.Index) == index && r.Header.Flags&(syscall.RTF_GATEWAY|syscall.RTF_REJECT|syscall.RTF_BLACKHOLE) == 0
		if bits == best {
			direct = direct && allowed
		} else {
			best, direct = bits, allowed
		}
	}
	return direct && best > 0
}
