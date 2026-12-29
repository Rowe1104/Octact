package main

import (
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"octact/core/ports"
)

func TestWindowsProcessAndConPTY(t *testing.T) {
	p := platform{}
	mp, err := p.StartProcess(ports.ProcessRequest{
		Command: "echo bg-ok && ping -n 10 127.0.0.1 >nul",
	})
	if err != nil {
		t.Fatal(err)
	}
	if mp.PID() <= 0 || !mp.Running() {
		t.Fatalf("expected running process, pid=%d", mp.PID())
	}
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(string(mp.Output()), "bg-ok") && time.Now().Before(deadline) {
		time.Sleep(30 * time.Millisecond)
	}
	if !strings.Contains(string(mp.Output()), "bg-ok") {
		t.Fatalf("missing process output: %q", string(mp.Output()))
	}
	if err := mp.Kill(true); err != nil {
		t.Fatal(err)
	}
	if mp.Running() {
		t.Fatal("process still running after Kill")
	}

	list, err := p.ListOSProcesses("")
	if err != nil || len(list) == 0 {
		t.Fatalf("ListOSProcesses failed: %d %v", len(list), err)
	}

	// ConPTY real interactive test.
	pty, err := p.OpenPTY(ports.PTYRequest{Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	defer pty.Close()
	if err := pty.Resize(ports.PTYSize{Rows: 30, Cols: 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := pty.Write([]byte("echo CONPTY_OK\r\nexit\r\n")); err != nil {
		t.Fatal(err)
	}
	var collected string
	buf := make([]byte, 4096)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			n, err := pty.Read(buf)
			if n > 0 {
				collected += string(buf[:n])
				if strings.Contains(collected, "CONPTY_OK") {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	select {
	case <-readDone:
	case <-time.After(5 * time.Second):
		t.Fatalf("ConPTY timed out, collected=%q", collected)
	}
	if !strings.Contains(collected, "CONPTY_OK") {
		t.Fatalf("ConPTY missing CONPTY_OK: %q", collected)
	}
}

func TestWindowsPTYCloseDoesNotTerminateReapedJob(t *testing.T) {
	origTerm := ptyTerminateJob
	var termCalls atomic.Int32
	ptyTerminateJob = func(job uintptr) {
		termCalls.Add(1)
		origTerm(job)
	}
	t.Cleanup(func() { ptyTerminateJob = origTerm })

	p := platform{}
	sess, err := p.OpenPTY(ports.PTYRequest{
		Command: "exit /b 0",
		Rows:    24,
		Cols:    80,
	})
	if err != nil {
		t.Fatal(err)
	}
	cp := sess.(*conPTY)
	select {
	case <-cp.Done():
	case <-time.After(5 * time.Second):
		_ = sess.Close()
		t.Fatal("ConPTY exit timed out")
	}
	select {
	case <-cp.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("ConPTY cleanup timed out")
	}
	cp.mu.Lock()
	jobAfterExit := cp.job
	cp.mu.Unlock()
	if jobAfterExit != 0 {
		t.Fatalf("expected job handle to be zeroed after exit cleanup, got %v", jobAfterExit)
	}
	beforeClose := termCalls.Load()
	if err := sess.Close(); err != nil {
		t.Fatal(err)
	}
	if err := sess.Close(); err != nil {
		t.Fatal(err)
	}
	if got := termCalls.Load(); got != beforeClose {
		t.Fatalf("Close terminated job handle after natural exit cleanup: before=%d after=%d", beforeClose, got)
	}
}

func TestForegroundShowMode(t *testing.T) {
	req := ports.ProcessRequest{Foreground: true, Visible: true, Argv: []string{"app.exe"}}
	if mode, err := processShowMode(req); err != nil || mode != syscall.SW_SHOWNORMAL {
		t.Fatal(mode, err)
	}
	req.Visible = false
	if _, err := processShowMode(req); err == nil {
		t.Fatal("accepted an invisible foreground launch")
	}
	req.Visible = true
	req.Command = "app"
	if _, err := processShowMode(req); err == nil {
		t.Fatal("accepted a shell foreground launch")
	}
}

// Inspect the real child STARTUPINFO without opening anything on a CI desktop.
func TestProcessShowWindow(t *testing.T) {
	const key = "OCTACT_TEST_SHOW_WINDOW"
	if want := os.Getenv(key); want != "" {
		var si syscall.StartupInfo
		if err := syscall.GetStartupInfo(&si); err != nil || si.Flags&syscall.STARTF_USESHOWWINDOW == 0 || strconv.Itoa(int(si.ShowWindow)) != want {
			t.Fatalf("startup flags=%x show=%d want=%s err=%v", si.Flags, si.ShowWindow, want, err)
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, show := range []int{syscall.SW_HIDE, syscall.SW_SHOWNOACTIVATE} {
		mp, err := (platform{}).StartProcess(ports.ProcessRequest{
			Argv:    []string{exe, "-test.run=^TestProcessShowWindow$"},
			Env:     map[string]string{key: strconv.Itoa(show)},
			Visible: show != syscall.SW_HIDE,
		})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-mp.Done():
			if code, ok := mp.ExitCode(); !ok || code != 0 {
				t.Fatalf("show=%d exit=%d: %s", show, code, mp.Output())
			}
		case <-time.After(10 * time.Second):
			_ = mp.Kill(true)
			t.Fatal("startup probe timed out")
		}
	}
}
