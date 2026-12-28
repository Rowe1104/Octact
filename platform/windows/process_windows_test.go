package main

import (
	"strings"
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
