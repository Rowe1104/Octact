package main

import (
	"encoding/binary"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// A tuntap, bridge or veth has no backing device under sysfs. Reject
// stacked links as well, even if their names resemble physical Ethernet.
func (platform) LANPhysical(index int, name string) bool {
	if filepath.Base(name) != name || name == "." || name == ".." {
		return false
	}
	root := filepath.Join("/sys/class/net", name)
	device, e := os.Stat(filepath.Join(root, "device"))
	if e != nil || !device.IsDir() {
		return false
	}
	read := func(key string) string {
		b, _ := os.ReadFile(filepath.Join(root, key))
		return strings.TrimSpace(string(b))
	}
	return read("type") == "1" && read("iflink") == strconv.Itoa(index) && read("ifindex") == strconv.Itoa(index)
}

// Ask the kernel for the actual unicast route, including policy routing.
func (platform) LANDirect(index int, remote netip.Addr) bool {
	if index <= 0 || !remote.IsPrivate() || remote.Zone() != "" {
		return false
	}
	fd, e := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, syscall.NETLINK_ROUTE)
	if e != nil {
		return false
	}
	defer syscall.Close(fd)
	if syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &syscall.Timeval{Usec: 200000}) != nil {
		return false
	}
	b := make([]byte, 32+len(remote.AsSlice()))
	order := binary.NativeEndian
	order.PutUint32(b, uint32(len(b)))
	order.PutUint16(b[4:], syscall.RTM_GETROUTE)
	order.PutUint16(b[6:], syscall.NLM_F_REQUEST)
	b[16] = syscall.AF_INET
	if remote.Is6() {
		b[16] = syscall.AF_INET6
	}
	b[17] = byte(remote.BitLen())
	order.PutUint16(b[28:], uint16(len(b)-28))
	order.PutUint16(b[30:], syscall.RTA_DST)
	copy(b[32:], remote.AsSlice())
	if syscall.Sendto(fd, b, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}) != nil {
		return false
	}
	var reply [4096]byte
	n, from, e := syscall.Recvfrom(fd, reply[:], 0)
	source, ok := from.(*syscall.SockaddrNetlink)
	if e != nil || !ok || source.Pid != 0 {
		return false
	}
	msgs, e := syscall.ParseNetlinkMessage(reply[:n])
	if e != nil || len(msgs) != 1 || msgs[0].Header.Type != syscall.RTM_NEWROUTE || len(msgs[0].Data) < 12 || msgs[0].Data[7] != syscall.RTN_UNICAST {
		return false
	}
	attrs, e := syscall.ParseNetlinkRouteAttr(&msgs[0])
	if e != nil {
		return false
	}
	direct := false
	for _, a := range attrs {
		switch a.Attr.Type {
		case syscall.RTA_GATEWAY, syscall.RTA_MULTIPATH:
			return false
		case syscall.RTA_OIF:
			direct = len(a.Value) == 4 && int(order.Uint32(a.Value)) == index
		}
	}
	return direct
}
