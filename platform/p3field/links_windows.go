//go:build octact_native && octact_ice_lab

package p3field

import (
	"errors"
	"net/netip"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
	"octact/core/ports"
)

// On Windows net.Interfaces plus Addrs on every interface walks the whole
// adapter list once per interface. Preserve per-check freshness with one
// complete enumeration, including inactive adapters and both address families.
func (Host) Snapshot() ports.FieldSnapshot { return windowsLinks }

func windowsLinks() ([]ports.FieldLink, error) {
	const flags = windows.GAA_FLAG_INCLUDE_PREFIX | windows.GAA_FLAG_INCLUDE_GATEWAYS
	size := uint32(32 << 10)
	for size <= 4<<20 {
		buf := make([]byte, size)
		head := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0, head, &size)
		if errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) && size > uint32(len(buf)) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if size == 0 {
			return nil, os.ErrInvalid
		}
		out, err := adapterLinks(head)
		runtime.KeepAlive(buf)
		return out, err
	}
	return nil, os.ErrInvalid
}

func adapterLinks(head *windows.IpAdapterAddresses) ([]ports.FieldLink, error) {
	var links []ports.FieldLink
	for adapter := head; adapter != nil; adapter = adapter.Next {
		// net.Interface.Addrs returns anycast without prefix information.
		// The original strict parser rejects that incomplete snapshot too.
		if adapter.FirstAnycastAddress != nil {
			return nil, os.ErrInvalid
		}
		for u := adapter.FirstUnicastAddress; u != nil; u = u.Next {
			if u.Address.Sockaddr == nil {
				return nil, os.ErrInvalid
			}
			ip, ok := netip.AddrFromSlice(u.Address.IP())
			if !ok || ip.Is4In6() || int(u.OnLinkPrefixLength) > ip.BitLen() {
				return nil, os.ErrInvalid
			}
			index := adapter.IfIndex
			if ip.Is6() {
				index = adapter.Ipv6IfIndex
			}
			links = append(links, ports.FieldLink{Index: int(index),
				Prefix:   netip.PrefixFrom(ip, int(u.OnLinkPrefixLength)),
				Active:   adapter.OperStatus == windows.IfOperStatusUp && u.DadState == windows.IpDadStatePreferred,
				Loopback: adapter.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK,
			})
		}
	}
	return links, nil
}
