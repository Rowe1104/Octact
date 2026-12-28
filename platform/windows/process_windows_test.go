package main

import (
	"strings"
	"sync/atomic"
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
