package main

import (
	"net/netip"
	"path/filepath"
	"syscall"
	"unsafe"
)

// Resolve the system directory from the OS, never PATH, an environment
// variable, the working directory or the application directory.
var ipHelper = func() *syscall.LazyDLL {
	var dir [32768]uint16
	n, _, _ := kernel.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&dir[0])), uintptr(len(dir)))
	if n == 0 || n >= uintptr(len(dir)) {
		return nil
	}
	root := syscall.UTF16ToString(dir[:n])
	if !filepath.IsAbs(root) {
		return nil
	}
	return syscall.NewLazyDLL(filepath.Join(root, "iphlpapi.dll"))
}()

// Fixed prefix of MIB_IF_ROW2. Both supported architectures use the same
// Windows SDK layout. Reserve the entire counter tail for GetIfEntry2.
type interfaceRow struct {
	luid                                                uint64
	index                                               uint32
	guid                                                [16]byte
	alias, description                                  [257]uint16
	addressLength                                       uint32
	address, permanent                                  [32]byte
	mtu, kind, tunnel, media, medium, access, direction uint32
	flags                                               uint8
	tail                                                [64]uint64
}

func (platform) LANPhysical(index int, name string) bool {
	if ipHelper == nil || index <= 0 {
		return false
	}
	row := interfaceRow{index: uint32(index)}
	rc, _, _ := ipHelper.NewProc("GetIfEntry2").Call(uintptr(unsafe.Pointer(&row)))
	return rc == 0 && row.flags&1 != 0 && (row.kind == 6 || row.kind == 71) && row.tunnel == 0 && syscall.UTF16ToString(row.alias[:]) == name
}

type inetAddress struct {
	family uint16
	port   uint16
	data   [24]byte
}

func (platform) LANDirect(index int, remote netip.Addr) bool {
	if ipHelper == nil || index <= 0 || !remote.IsPrivate() || remote.Zone() != "" {
		return false
	}
	var dst, src inetAddress
	if remote.Is4() {
		dst.family = syscall.AF_INET
		copy(dst.data[:4], remote.AsSlice())
	} else {
		dst.family = syscall.AF_INET6
		copy(dst.data[4:20], remote.AsSlice())
	}
	var best uint32
	rc, _, _ := ipHelper.NewProc("GetBestInterfaceEx").Call(uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&best)))
	if rc != 0 || int(best) != index {
		return false
	}
	// MIB_IPFORWARD_ROW2: LUID, index, IP_ADDRESS_PREFIX, next hop.
	var route struct {
		luid   uint64
		index  uint32
		prefix [32]byte
		next   inetAddress
		tail   [16]uint64
	}
	rc, _, _ = ipHelper.NewProc("GetBestRoute2").Call(0, uintptr(best), 0, uintptr(unsafe.Pointer(&dst)), 0, uintptr(unsafe.Pointer(&route)), uintptr(unsafe.Pointer(&src)))
	return rc == 0 && route.index == best && route.next.data == [24]byte{}
}
