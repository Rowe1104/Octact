//go:build octact_native && octact_ice_lab

package p3field

import (
	"net/netip"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestFieldWindowsAdapterView(t *testing.T) {
	for _, ip := range []netip.Addr{netip.MustParseAddr("10.0.3.2"), netip.MustParseAddr("fd11::2")} {
		var raw syscall.RawSockaddrAny
		u := windows.IpAdapterUnicastAddress{DadState: windows.IpDadStatePreferred, OnLinkPrefixLength: 24}
		u.Address.Sockaddr = &raw
		if ip.Is4() {
			a := (*windows.RawSockaddrInet4)(unsafe.Pointer(&raw))
			a.Family, a.Addr = windows.AF_INET, ip.As4()
			u.Address.SockaddrLength = int32(unsafe.Sizeof(*a))
		} else {
			a := (*windows.RawSockaddrInet6)(unsafe.Pointer(&raw))
			a.Family, a.Addr = windows.AF_INET6, ip.As16()
			u.Address.SockaddrLength = int32(unsafe.Sizeof(*a))
			u.OnLinkPrefixLength = 64
		}
		adapter := windows.IpAdapterAddresses{OperStatus: windows.IfOperStatusUp, FirstUnicastAddress: &u}
		got, err := adapterLinks(&adapter)
		if err != nil || len(got) != 1 || !got[0].Active || got[0].Prefix != netip.PrefixFrom(ip, int(u.OnLinkPrefixLength)) {
			t.Fatal("snapshot mismatch")
		}
		adapter.OperStatus = windows.IfOperStatusDown
		got, err = adapterLinks(&adapter)
		if err != nil || len(got) != 1 || got[0].Active {
			t.Fatal("missing inactive alias")
		}
		adapter.FirstAnycastAddress = &windows.IpAdapterAnycastAddress{}
		if _, err = adapterLinks(&adapter); err == nil {
			t.Fatal("accepted prefixless anycast")
		}
	}
}
