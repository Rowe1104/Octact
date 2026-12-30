package main

import (
	"net/netip"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestRouteEvidence(t *testing.T) {
	for _, ip := range []string{"0.0.0.0", "10.1.1.1", "::", "fe80::1"} {
		addr := netip.MustParseAddr(ip)
		sock := socketAddress(addr)
		if got := routeIP((*windows.RawSockaddrInet)(unsafe.Pointer(&sock))); got != addr {
			t.Fatalf("route address: %s", got)
		}
	}
	for _, tc := range []struct {
		kind  uint32
		flags uint8
		up    uint32
		want  bool
	}{
		{6, 1, 1, true}, {71, 1, 1, true}, {6, 0, 1, false}, {6, 3, 1, false}, {6, 129, 1, false}, {131, 1, 1, false}, {6, 1, 2, false},
	} {
		link := windows.MibIfRow2{Type: tc.kind, InterfaceAndOperStatusFlags: tc.flags, OperStatus: tc.up}
		if physicalLink(&link) != tc.want {
			t.Fatal(tc)
		}
	}
}
