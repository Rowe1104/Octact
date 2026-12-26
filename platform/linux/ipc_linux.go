package main

import (
	"syscall"

	"octact/core/ports"
	"octact/platform/internal/uds"
)

func newLocalIPC(privateRoot string) ports.LocalIPC { return uds.New(privateRoot, peerIdentity) }
func peerIdentity(fd int) (uint32, int, error) {
	cred, err := syscall.GetsockoptUcred(fd, syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	if err != nil {
		return 0, 0, err
	}
	return cred.Uid, int(cred.Pid), nil
}
