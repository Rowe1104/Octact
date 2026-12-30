package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstalledCommand(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "安装 & 🧭")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "octact-cli.exe")
	if _, err := installedCommand(dir, exe); err == nil {
		t.Fatal("missing launcher")
	}
	gui := filepath.Join(dir, "Octact.exe")
	if err := os.WriteFile(gui, nil, 0600); err != nil {
		t.Fatal(err)
	}
	cmd, err := installedCommand(dir, exe)
	if err != nil || cmd != "\""+gui+"\" --autostart" {
		t.Fatal(cmd, err)
	}
	if _, err := installedCommand(dir, filepath.Join(t.TempDir(), "octact-cli.exe")); err == nil {
		t.Fatal("foreign instance")
	}
	if approved([]byte{2, 0, 0, 0}) != nil || approved([]byte{3, 0, 0, 0}) != os.ErrPermission || approved(nil) == nil {
		t.Fatal("startup veto")
	}
}
