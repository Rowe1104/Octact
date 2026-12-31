package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoginLifecycle(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(t.TempDir(), "设置 & 🧭")
	install := func(id string) loginEntry {
		t.Helper()
		name := "login-00000000-0000-0000-0000-00000000000" + id
		if err := os.Symlink("octact", filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(name, filepath.Join(dir, "login")); err != nil {
			t.Fatal(err)
		}
		e, err := entryAt(cfg, dir)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	e := install("1")
	if on, err := e.enabled(); on || err != nil {
		t.Fatal(on, err)
	}
	if err := e.set(true); err != nil {
		t.Fatal(err)
	}
	if on, err := e.enabled(); !on || err != nil || !strings.Contains(e.content(), " desktop --autostart") {
		t.Fatal(on, err)
	}
	if err := os.Remove(e.command); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "login")); err != nil {
		t.Fatal(err)
	}
	e = install("2")
	if on, err := e.enabled(); on || err != nil {
		t.Fatal("revived", err)
	}
	if err := e.set(true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.file, []byte(e.content()+"Hidden=true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if on, err := e.enabled(); on || err != nil {
		t.Fatal("XDG disabled", err)
	}
	if err := e.set(false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.file, []byte("unowned"), 0600); err != nil {
		t.Fatal(err)
	}
	if e.set(true) == nil || e.set(false) == nil {
		t.Fatal("overwrote foreign entry")
	}
}
