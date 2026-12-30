package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"octact/core/testdata/updatetest"
)

func TestUpdateLockAndSharedImage(t *testing.T) { updatetest.FileOperations(t, platform{}) }
func TestNativeUpdateTransaction(t *testing.T)  { updatetest.Transaction(t, platform{}) }

func TestRetiredCLI(t *testing.T) {
	if os.Getenv("OCTACT_RETIRED_TEST") == "1" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	dir := filepath.Join(t.TempDir(), "升级 [a]")
	meta := filepath.Join(dir, "resources", "metadata")
	if err := os.MkdirAll(meta, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path string, data []byte) {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	exe := filepath.Join(dir, "octact-cli.exe")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	write(exe, data)
	write(filepath.Join(meta, "INSTALL.json"), []byte("{}"))
	retired := fmt.Sprintf("%s.%x.old", exe, sha256.Sum256(data))
	unrelated := exe + "." + strings.Repeat("0", 64) + ".old"
	write(unrelated, []byte("keep"))
	// Cleanups run in reverse order, after both child processes exit.
	t.Cleanup(func() {
		cleanRetiredCLI(exe)
		if _, err := os.Stat(retired); !os.IsNotExist(err) {
			t.Error("retired image still present", err)
		}
		for name, want := range map[string]string{exe: "new", unrelated: "keep"} {
			if got, err := os.ReadFile(name); err != nil || string(got) != want {
				t.Error("unexpected cleanup", name, err)
			}
		}
	})
	// t.Context is canceled before t.Cleanup. Let stdin EOF end the children.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	for range 2 {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestRetiredCLI$")
		cmd.Env = append(os.Environ(), "OCTACT_RETIRED_TEST=1")
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			in.Close()
			if err := cmd.Wait(); err != nil {
				t.Error(err)
			}
		})
	}
	if err := os.Rename(exe, retired); err != nil {
		t.Fatal(err)
	}
	write(exe, []byte("new"))
	cleanRetiredCLI(exe)
	if _, err := os.Stat(retired); err != nil {
		t.Fatal("lost mapped CLI", err)
	}
}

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

func TestStableClientExecutable(t *testing.T) {
	root := filepath.Join(t.TempDir(), "中文 [实例]")
	dir := filepath.Join(root, "resources", "versions", strings.Repeat("a", 64))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(dir, "octact-cli.exe")
	h := platform{}
	if h.ClientExecutable(image) != image {
		t.Fatal("redirected a portable layout")
	}
	if err := os.WriteFile(filepath.Join(root, "resources", "current.dat"), []byte("marker"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := h.ClientExecutable(image); got != filepath.Join(root, "octact-cli.exe") {
		t.Fatal(got)
	}
	wrong := filepath.Join(root, "resources", "versions", strings.Repeat("g", 64), "octact-cli.exe")
	if h.ClientExecutable(wrong) != wrong {
		t.Fatal("invalid version directory")
	}
}

func TestStartupPipe(t *testing.T) {
	for _, mode := range []string{"before", "during", "accepted"} {
		t.Run(mode, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			var read syscall.Handle
			process, err := syscall.GetCurrentProcess()
			if err != nil {
				t.Fatal(err)
			}
			if err = syscall.DuplicateHandle(process, syscall.Handle(r.Fd()), process, &read, 0, false, syscall.DUPLICATE_SAME_ACCESS); err != nil {
				t.Fatal(err)
			}
			r.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if mode == "before" {
				if _, err = w.Write([]byte{1}); err != nil {
					t.Fatal(err)
				}
				w.Close()
			}
			surface := webSurface{startupPipe: read}
			surface.WatchStartup(cancel)
			switch mode {
			case "before":
				if ctx.Err() == nil {
					t.Fatal("admitted expired process")
				}
			case "during":
				if _, err = w.Write([]byte{1}); err != nil {
					t.Fatal(err)
				}
				select {
				case <-ctx.Done():
				case <-time.After(3 * time.Second):
					t.Fatal("running trial did not shut down")
				}
			case "accepted":
				w.Close()
				select {
				case <-ctx.Done():
					t.Fatal("healthy process canceled on EOF")
				case <-time.After(50 * time.Millisecond):
				}
			}
		})
	}
}
