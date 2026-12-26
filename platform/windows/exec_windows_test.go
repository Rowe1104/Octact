package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"octact/core/ports"
)

// Only this test binary is launched. No service, external command, or
// caller-controlled executable is used by the native fixture.
func TestProcessFixture(t *testing.T) {
	args := os.Args
	i := slices.Index(args, "--")
	if i < 0 {
		return
	}
	args = args[i+1:]
	switch args[0] {
	case "args":
		if os.Getenv("OCTACT_TEST_SECRET") != "" || os.Getenv("PATH") != "" || os.Getenv("LANG") != "C.UTF-8" {
			os.Exit(80)
		}
		cwd, _ := os.Getwd()
		if cwd != args[1] {
			os.Exit(81)
		}
		json.NewEncoder(os.Stdout).Encode(args[2:])
		fmt.Fprint(os.Stderr, "诊断😀")
		os.Exit(23)
	case "flood":
		for range 2048 {
			fmt.Fprint(os.Stdout, strings.Repeat("x", 4096))
			fmt.Fprint(os.Stderr, strings.Repeat("y", 4096))
		}
		os.Exit(0)
	case "tree", "leader":
		path, _ := os.Executable()
		child, err := os.StartProcess(path, []string{path, "-test.run=^TestProcessFixture$", "--", "sleep"}, &os.ProcAttr{Files: []*os.File{os.Stdin, os.Stdout, os.Stderr}, Env: []string{}})
		if err != nil {
			os.Exit(82)
		}
		b, _ := json.Marshal([]int{os.Getpid(), child.Pid})
		if os.WriteFile("pids", b, 0600) != nil {
			os.Exit(83)
		}
		if args[0] == "leader" {
			for {
				if _, err := os.Stat("release"); err == nil {
					os.Exit(37)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
	case "sleep":
	default:
		os.Exit(84)
	}
	time.Sleep(30 * time.Second)
	os.Exit(85)
}

func nativeCommand(t *testing.T, args ...string) ports.Command {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "中文 😀")
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return ports.Command{Argv: append([]string{exe, "-test.run=^TestProcessFixture$", "--"}, args...), Dir: dir, Env: []string{"LANG=C.UTF-8"}, BeforeStart: func() error { return nil }, Stdout: io.Discard, Stderr: io.Discard}
}

// Exercise the job mechanism under the test runner. The public port
// additionally requires a separately provisioned restricted token.
func executeJob(ctx context.Context, c ports.Command) (int64, error) {
	pins, err := c.Pin(platform{})
	if err != nil {
		return 0, err
	}
	defer pins.Close()
	return runJob(ctx, c, pins)
}

func TestWindowsJob(t *testing.T) {
	t.Setenv("OCTACT_TEST_SECRET", "must-not-leak")
	c := nativeCommand(t, "args")
	args := []string{"", "中文 😀", "e\u0301", "a b", "hello\nthere", "\\", "end \\", "quoted\"", "a\\\"b"}
	c.Argv = append(append(c.Argv, c.Dir), args...)
	var out, e bytes.Buffer
	c.Stdout, c.Stderr = &out, &e
	code, err := executeJob(t.Context(), c)
	if err != nil || code != 23 {
		t.Fatal("start", code, err)
	}
	// The instrumented child cannot inherit the host GOCOVERDIR.
	diagnostic := e.String()
	if testing.CoverMode() != "" {
		diagnostic = strings.TrimSuffix(diagnostic, "warning: GOCOVERDIR not set, no coverage data emitted\n")
	}
	var got []string
	if json.Unmarshal(out.Bytes(), &got) != nil || !slices.Equal(got, args) || diagnostic != "诊断😀" {
		t.Fatalf("argv or pipes: stdout=%q stderr=%q", out.String(), e.String())
	}
	c = nativeCommand(t, "flood")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if code, err := executeJob(ctx, c); err != nil || code != 0 {
		t.Fatal(code, err)
	}
}

func TestWindowsJobTree(t *testing.T) {
	for _, mode := range []string{"timeout", "cancel", "leader"} {
		t.Run(mode, func(t *testing.T) {
			arg := "tree"
			if mode == "leader" {
				arg = mode
			}
			c := nativeCommand(t, arg)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				code, err := executeJob(ctx, c)
				if mode == "leader" && err == nil && code != 37 {
					err = fmt.Errorf("leader code %d", code)
				}
				done <- err
			}()
			var pids []uint32
			for {
				b, _ := os.ReadFile(filepath.Join(c.Dir, "pids"))
				if json.Unmarshal(b, &pids) == nil && len(pids) == 2 {
					break
				}
				select {
				case err := <-done:
					t.Fatal("failed before spawn", err)
				case <-time.After(10 * time.Millisecond):
				}
			}
			var handles []syscall.Handle
			for _, pid := range pids {
				h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, pid)
				if err != nil {
					t.Fatal(err)
				}
				defer syscall.CloseHandle(h)
				handles = append(handles, h)
			}
			switch mode {
			case "cancel":
				cancel()
			case "leader":
				if err := os.WriteFile(filepath.Join(c.Dir, "release"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case err := <-done:
				if mode == "leader" && err != nil || mode != "leader" && (err == nil || !errors.Is(err, ctx.Err())) {
					t.Fatal("exit", err)
				}
			case <-time.After(6 * time.Second):
				t.Fatal("cleanup timed out")
			}
			for _, h := range handles {
				if event, err := syscall.WaitForSingleObject(h, 0); err != nil || event != syscall.WAIT_OBJECT_0 {
					t.Fatal("residual process", event, err)
				}
			}
		})
	}
}

func TestWindowsJobDenied(t *testing.T) {
	c := nativeCommand(t, "args")
	exe := c.Argv[0]
	link := filepath.Join(c.Dir, "link.exe")
	t.Run("symlink", func(t *testing.T) {
		if err := os.Symlink(exe, link); err != nil {
			if errors.Is(err, syscall.ERROR_PRIVILEGE_NOT_HELD) {
				t.Skip("no symlink privilege")
			}
			t.Fatal(err)
		}
		c.Argv[0] = link
		if _, err := executeJob(t.Context(), c); !errors.Is(err, ports.ErrProgram) {
			t.Fatal(err)
		}
	})
	cmd := exec.CommandContext(t.Context(), filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), "/d", "/c", "mklink", "/J", "redirect", filepath.Dir(exe))
	cmd.Dir = c.Dir
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	redirect := filepath.Join(c.Dir, "redirect", filepath.Base(exe))
	bad := filepath.Join(c.Dir, "bad.txt")
	if err := os.WriteFile(bad, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Base(exe), redirect, c.Dir, bad} {
		c.Argv[0] = path
		if _, err := executeJob(t.Context(), c); !errors.Is(err, ports.ErrProgram) {
			t.Fatal(err)
		}
	}
	c.Argv[0] = exe
	c.Env = []string{"UNAPPROVED=x"}
	if _, err := executeJob(t.Context(), c); !errors.Is(err, ports.ErrProgram) {
		t.Fatal(err)
	}
	c.Env = []string{}
	c.BeforeStart = func() error { return os.ErrPermission }
	if _, err := executeJob(t.Context(), c); !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
}

func TestWritableImageDenied(t *testing.T) {
	c := nativeCommand(t, "args")
	c.Argv[0] = filepath.Join(c.Dir, "writable.exe")
	if err := os.WriteFile(c.Argv[0], []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	pins, err := c.Pin(platform{})
	if err != nil {
		t.Fatal(err)
	}
	defer pins.Close()
	if immutableImage(pins.Program.(*handle)) {
		t.Fatal("writable program")
	}
	if _, err = (platform{}).Execute(t.Context(), c); !errors.Is(err, ports.ErrProgram) && !errors.Is(err, ports.ErrIsolation) {
		t.Fatal(err)
	}
}
