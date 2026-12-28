package main

import (
	"os"
	"path/filepath"
	"testing"

	"octact/core/ports"
)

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
