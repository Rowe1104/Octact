package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"octact/core/ports"
)

func TestWindowsReadPin(t *testing.T) {
	dir := fixtureRoot(t)
	parent := pinDir(t, dir).(ports.ReadParent)
	for _, mode := range []string{"rotate", "acl", "link"} {
		t.Run(mode, func(t *testing.T) {
			name := mode + ".log"
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, []byte("initial"), 0600); err != nil {
				t.Fatal(err)
			}
			h, err := parent.ReadChild(name)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			f := h.(ports.ReadFile)
			if n, err := f.ReadSize(); err != nil || n != 7 {
				t.Fatal(n, err)
			}
			switch mode {
			case "rotate":
				if err = os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(path, []byte("updated"), 0600); err != nil {
					t.Fatal(err)
				}
				fresh, err := parent.ReadChild(name)
				if err != nil {
					t.Fatal(err)
				}
				defer fresh.Close()
				data := make([]byte, 7)
				if _, err = f.ReadAt(data, 0); err != nil || string(data) != "initial" || fresh.ID() == f.ID() {
					t.Fatal("lost pin", err)
				}
				return
			case "acl":
				// Preserve grants but change inheritance only on the temporary file.
				tool := filepath.Join(os.Getenv("SystemRoot"), "System32", "icacls.exe")
				if err = exec.CommandContext(t.Context(), tool, path, "/inheritance:d").Run(); err != nil {
					t.Fatal(err)
				}
			case "link":
				if err = os.Link(path, path+".other"); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = f.ReadSize(); err == nil {
				t.Fatal("changed handle accepted")
			}
		})
	}
}
