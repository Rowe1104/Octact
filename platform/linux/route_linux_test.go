package main

import (
	"encoding/binary"
	"net/netip"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRouteRequest(t *testing.T) {
	for _, tc := range []struct {
		local, remote string
		udp           bool
		family, proto byte
	}{
		{"192.168.3.1:12567", "192.168.3.2:8090", false, unix.AF_INET, unix.IPPROTO_TCP},
		{"192.168.3.1:3456", "192.168.3.2:4433", true, unix.AF_INET, unix.IPPROTO_UDP},
		{"[fd12::1]:1234", "[fd12::2]:50000", true, unix.AF_INET6, unix.IPPROTO_UDP},
	} {
		l, r := netip.MustParseAddrPort(tc.local), netip.MustParseAddrPort(tc.remote)
		msgs, err := syscall.ParseNetlinkMessage(routeRequest(l, r, tc.udp))
		if err != nil || len(msgs) != 1 || msgs[0].Header.Type != unix.RTM_GETROUTE || msgs[0].Data[0] != tc.family {
			t.Fatal("invalid route request")
		}
		// syscall only decodes attributes on route replies.
		msgs[0].Header.Type = unix.RTM_NEWROUTE
		attrs, err := syscall.ParseNetlinkRouteAttr(&msgs[0])
		if err != nil {
			t.Fatal(err)
		}
		fields := map[uint16][]byte{}
		for _, a := range attrs {
			fields[a.Attr.Type] = a.Value
		}
		src, _ := netip.AddrFromSlice(fields[unix.RTA_SRC])
		dst, _ := netip.AddrFromSlice(fields[unix.RTA_DST])
		if src != l.Addr() || dst != r.Addr() || fields[unix.RTA_IP_PROTO][0] != tc.proto ||
			binary.BigEndian.Uint16(fields[unix.RTA_SPORT]) != l.Port() || binary.BigEndian.Uint16(fields[unix.RTA_DPORT]) != r.Port() {
			t.Fatal("lookup does not match the socket")
		}
	}
}
