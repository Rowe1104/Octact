package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"octact/core/ports"
)

// Expand short names only in the fresh fixture root, before creating
// test entries. All paths under test still go through exact enumeration.
func fixtureRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func pinDir(t *testing.T, p string) ports.Handle {
	t.Helper()
	v := filepath.VolumeName(p)
	h, err := (platform{}).Volume(strings.ToUpper(v) + "/")
	if err != nil {
		t.Fatal("volume", err)
	}
	first := h
	t.Cleanup(func() { first.Close() })
	for _, name := range strings.Split(p[len(v)+1:], "\\") {
		names, err := h.Names()
		if err != nil || !slices.Contains(names, name) {
			t.Fatal("enumerate", name, err)
		}
		next, err := h.Child(name)
		if err != nil {
			t.Fatal("pin", name, err)
		}
		t.Cleanup(func() { next.Close() })
		h = next
	}
	return h
}

func TestWindowsNoFollow(t *testing.T) {
	dir := fixtureRoot(t)
	child := filepath.Join(dir, "中文 😀 空格")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(child, "e\u0301.txt")
	if err := os.WriteFile(target, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	parent := pinDir(t, child)
	f, err := parent.Child(filepath.Base(target))
	if err != nil {
		t.Fatal(err)
	}
	if f.ID().Directory {
		t.Fatal("not regular")
	}
	if os.Rename(target, target+".old") == nil {
		t.Fatal("pinned target replaced")
	}
	if os.Rename(child, child+".old") == nil {
		t.Fatal("pinned parent replaced")
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Link(target, filepath.Join(child, "hard")); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(target+":stream", []byte("ads"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"hard", filepath.Base(target), filepath.Base(target) + ":stream", "NUL", "COM1", "..", "a\\b", "a/b", "\""} {
		if h, err := parent.Child(name); err == nil {
			h.Close()
			t.Errorf("allowed %q", name)
		}
	}
	t.Run("symlink", func(t *testing.T) {
		dest := filepath.Join(dir, "dest")
		if err := os.Mkdir(dest, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(dest, filepath.Join(child, "link")); err != nil {
			if errors.Is(err, syscall.ERROR_PRIVILEGE_NOT_HELD) {
				t.Skip("symlink creation requires Windows privilege")
			}
			t.Fatal(err)
		}
		if h, err := parent.Child("link"); err == nil {
			h.Close()
			t.Fatal("followed symlink")
		}
	})
	t.Run("junction", func(t *testing.T) {
		dest := filepath.Join(dir, "jdest")
		if err := os.Mkdir(dest, 0700); err != nil {
			t.Fatal(err)
		}
		// mklink /J is a cmd builtin. Both paths are private test fixtures.
		cmd := exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", "mklink", "/J", "junction", dest)
		cmd.Dir = child
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("junction %v %x", err, out)
		}
		if h, err := parent.Child("junction"); err == nil {
			h.Close()
			t.Fatal("followed junction")
		}
	})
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
