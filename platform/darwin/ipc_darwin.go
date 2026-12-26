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
	// LOCAL_PEERPID must agree with the private indicator launch handle.
	var pid int32
	size = 4
	_, _, errno = syscall.Syscall6(syscall.SYS_GETSOCKOPT, uintptr(fd), 0, 2, uintptr(unsafe.Pointer(&pid)), uintptr(unsafe.Pointer(&size)), 0)
	if errno != 0 || size != 4 || pid <= 0 {
		// Preserve credential-only UDS clients (e.g. socketpairs). PID 0 can
		// never authenticate the launch-bound indicator or its parent.
		return cred.UID, 0, nil
	}
	return cred.UID, int(pid), nil
}
