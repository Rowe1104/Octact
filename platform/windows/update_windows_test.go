package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"octact/core/testdata/updatetest"
)

func TestUpdateLockAndSharedImage(t *testing.T) { updatetest.FileOperations(t, platform{}) }
func TestNativeUpdateTransaction(t *testing.T)  { updatetest.Transaction(t, platform{}) }

func TestUpdateReadDenied(t *testing.T) {
	// Deny only FILE_READ_DATA on a private throwaway file. Leave delete
	// and ACL restoration rights intact, including for elevated CI users.
	name := filepath.Join(t.TempDir(), "not-readable")
	if err := os.WriteFile(name, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(os.Getenv("SystemRoot"), "System32", "icacls.exe")
	if err := exec.CommandContext(t.Context(), tool, name, "/deny", "*S-1-1-0:(RD)").Run(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := exec.Command(tool, name, "/remove:d", "*S-1-1-0").Run(); err != nil {
			t.Error(err)
		}
	}()
	for _, exclusive := range []bool{false, true} {
		f, err := (platform{}).UpdateLock(name, exclusive)
		if err == nil {
			f.Close()
		}
		if !errors.Is(err, os.ErrPermission) {
			t.Fatalf("exclusive=%v: %v", exclusive, err)
		}
	}
}
