package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUpdateLockAndSharedImage(t *testing.T) {
	p := platform{}
	dir := t.TempDir()
	image := filepath.Join(dir, "octact.exe")
	if e := os.WriteFile(image, []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	active, e := p.UpdateLock(image, false)
	if e != nil {
		t.Fatal(e)
	}
	defer active.Close()
	second, e := p.UpdateLock(image, false)
	if e != nil {
		t.Fatal(e)
	}
	second.Close()
	if f, e := p.UpdateLock(image, true); e == nil {
		f.Close()
		t.Fatal("update allowed while active")
	}
	active.Close()
	writer, e := p.UpdateLock(image, true)
	if e != nil {
		t.Fatal(e)
	}
	defer writer.Close()
	if f, e := p.UpdateLock(image, true); e == nil {
		f.Close()
		t.Fatal("two writers")
	}
	if f, e := p.UpdateLock(image, false); e == nil {
		f.Close()
		t.Fatal("reader admitted")
	}
	if !p.UpdateSafe(writer) {
		t.Fatal("unsafe fixture")
	}
	if e = os.Link(image, filepath.Join(dir, "alias")); e != nil {
		t.Skip("no hardlinks")
	}
	if p.UpdateSafe(writer) {
		t.Fatal("hardlink")
	}
}
