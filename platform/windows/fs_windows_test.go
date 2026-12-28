package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"octact/core/app"
	"octact/core/ports"
)

func TestWindowsDesktopLegacyParent(t *testing.T) {
	base := t.TempDir()
	t.Setenv("APPDATA", base)
	t.Setenv("LOCALAPPDATA", filepath.Join(base, "Local"))
	t.Setenv("OCTACT_HOME", "")
	args := os.Args
	os.Args = args[:1]
	defer func() { os.Args = args }()
	root := filepath.Join(base, "Octact")
	legacy := filepath.Join(root, "default")
	fs := platform{}
	if err := fs.Secure(legacy); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"installed", "policy.yaml"} {
		if err := os.WriteFile(filepath.Join(legacy, name), []byte("legacy"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := app.DesktopDir()
	if err != nil || dir != filepath.Join(base, "Local", "Octact-v2") {
		t.Fatal(dir, err)
	}
	if err := fs.Secure(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OCTACT_HOME", root)
	if got, err := app.DesktopDir(); err != nil || got != root {
		t.Fatal("explicit home redirected", got, err)
	}
	if err := fs.Secure(root); err == nil {
		t.Skip("test parent already has a private ACL")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	t.Setenv("OCTACT_HOME", "")
	if err := os.WriteFile(filepath.Join(root, "config.json"), []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := app.DesktopDir()
	if err != nil || got != root || !errors.Is(fs.Secure(got), os.ErrPermission) {
		t.Fatal("insecure existing v2 root must be rejected in place", got, err)
	}
}

func TestWindowsExclusiveLockAndPublish(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "snapshot")
	fs := platform{}
	lock, err := fs.Lock(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	if other, err := fs.Lock(path + ".lock"); err == nil {
		other.Close()
		t.Fatal("duplicate lock")
	}
	for _, s := range []string{"old", "new"} {
		if err := ports.SaveState(fs, path, []byte(s)); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != s {
			t.Fatal("snapshot", err)
		}
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := fs.Lock(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	next.Close()
}

func TestWindowsSecureAndCheckFile(t *testing.T) {
	fs := platform{}
	dir := filepath.Join(t.TempDir(), "private-home")
	if err := fs.Secure(dir); err != nil {
		t.Fatalf("Secure fresh dir: %v", err)
	}
	if err := fs.Secure(dir); err != nil {
		t.Fatalf("Secure existing private dir: %v", err)
	}
	cfg := filepath.Join(dir, "config.json")
	if err := ports.SaveState(fs, cfg, []byte("{}\n")); err != nil {
		t.Fatalf("SaveState in private dir: %v", err)
	}
	if err := fs.CheckFile(cfg); err != nil {
		t.Fatalf("CheckFile in private dir: %v", err)
	}
}
