//go:build octact_native && octact_ice_lab && (darwin || linux)

package p3field

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFieldPrivateState(t *testing.T) {
	h := Host{}
	d := t.TempDir()
	if err := os.Chmod(d, 0700); err != nil || h.Private(d, true) != nil {
		t.Fatal("private directory")
	}
	path := filepath.Join(d, "node.lock")
	l, err := h.Lock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if second, err := h.Lock(path); err == nil {
		second.Close()
		t.Fatal("concurrent instance lock")
	}
	if h.Private(path, false) != nil {
		t.Fatal("private file")
	}
	alias := filepath.Join(d, "alias")
	if os.Symlink(path, alias) != nil || h.Private(alias, false) == nil {
		t.Fatal("symlink")
	}
	if os.Link(path, filepath.Join(d, "hard")) != nil || h.Private(path, false) == nil {
		t.Fatal("hard link")
	}
}
