package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"octact/core/testdata/synctest"
)

func TestSync(t *testing.T) { synctest.Run(t, platform{}) }
func TestSyncSymlink(t *testing.T) {
	synctest.RejectLink(t, platform{}, func(target, name string) error {
		err := os.Symlink(target, name)
		if errors.Is(err, syscall.ERROR_PRIVILEGE_NOT_HELD) {
			t.Skip("symlink privilege unavailable")
		}
		return err
	})
}

func TestSyncLockedFile(t *testing.T) { synctest.LockConflict(t, platform{}) }
func TestSyncJunction(t *testing.T) {
	synctest.RejectLink(t, platform{}, func(target, name string) error {
		return exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", "mklink", "/J", name, target).Run()
	})
}
