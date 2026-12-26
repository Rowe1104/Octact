package main

import (
	"syscall"
	"unsafe"

	"octact/core/ports"
	"octact/platform/internal/uds"
)

func newLocalIPC(privateRoot string) ports.LocalIPC { return uds.New(privateRoot, peerIdentity) }
func peerIdentity(fd int) (uint32, int, error) {
	// SOL_LOCAL / LOCAL_PEERCRED returns xucred version 0.
	var cred struct {
		Version, UID uint32
		Groups       int16
		Pad          uint16
		IDs          [16]uint32
	}
	size := uint32(unsafe.Sizeof(cred))
	_, _, errno := syscall.Syscall6(syscall.SYS_GETSOCKOPT, uintptr(fd), 0, 1, uintptr(unsafe.Pointer(&cred)), uintptr(unsafe.Pointer(&size)), 0)
	if errno != 0 {
		return 0, 0, errno
	}
	if size != uint32(unsafe.Sizeof(cred)) || cred.Version != 0 {
		return 0, 0, syscall.EACCES
	}
	return cred.UID, 0, nil
}
