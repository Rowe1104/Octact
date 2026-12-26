package main

import (
	"os"
	"path/filepath"
	"testing"

	"octact/core/testdata/updatetest"
)

func TestUpdateLockAndSharedImage(t *testing.T) { updatetest.FileOperations(t, platform{}) }
func TestNativeUpdateTransaction(t *testing.T)  { updatetest.Transaction(t, platform{}) }

func TestUpdateSystemAliases(t *testing.T) {
	p := platform{}
	for _, alias := range []string{"/var", "/tmp"} {
		real, e := filepath.EvalSymlinks(alias)
		if e != nil {
			t.Fatal(e)
		}
		if p.UpdateDirectory(alias+"/octact") != filepath.Join(real, "octact") {
			t.Fatal(alias)
		}
	}
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	alias := filepath.Join(dir, "other")
	if e = os.Symlink(dir, alias); e != nil {
		t.Fatal(e)
	}
	if p.UpdateDirectory(alias) != alias {
		t.Fatal("unexpected alias accepted")
	}
}
