package main

import (
	"os"
	"syscall"
	"testing"
)

func TestPeerCredentials(t *testing.T) {
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, fd := range pair {
		uid, _, err := peerIdentity(fd)
		syscall.Close(fd)
		if err != nil || uid != uint32(os.Geteuid()) {
			t.Fatal("peer credentials", err)
		}
	}
	if newLocalIPC(t.TempDir()) == nil {
		t.Fatal("missing IPC adapter")
	}
}
