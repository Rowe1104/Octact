package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"octact/core/ports"
)

// This test-only child can only re-execute the test image. It takes no
// arbitrary command or endpoint and runs with a clean environment.
func TestNativeChild(t *testing.T) {
	if len(os.Args) < 4 || os.Args[2] != "--" {
		return
	}
	if os.Getenv("OCTACT_TEST_SECRET") != "" {
		os.Exit(2)
	}
	switch os.Args[3] {
	case "tree":
		child, err := os.StartProcess(os.Args[0], []string{os.Args[0], "-test.run=^TestNativeChild$", "--", "wait"}, &os.ProcAttr{Files: []*os.File{nil, nil, nil}, Sys: &syscall.SysProcAttr{HideWindow: true}})
		if err != nil {
			os.Exit(3)
		}
		if os.WriteFile("child.pid", []byte(strconv.Itoa(child.Pid)), 0600) != nil {
			os.Exit(4)
		}
		time.Sleep(time.Minute)
	case "wait":
		time.Sleep(time.Minute)
	case "volume":
		for range 20000 {
			fmt.Println(strings.Repeat("x", 78))
		}
		time.Sleep(time.Minute)
	case "console":
		fmt.Println("终端就绪")
		var line string
		if _, err := fmt.Fscanln(os.Stdin, &line); err != nil {
			os.Exit(5)
		}
		fmt.Println("收到" + line)
	}
	os.Exit(0)
}

func testCommand(t *testing.T, mode string) ports.ManagedCommand {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OCTACT_TEST_SECRET", "must-not-inherit")
	return ports.ManagedCommand{Argv: []string{exe, "-test.run=^TestNativeChild$", "--", mode}, Dir: t.TempDir(), Check: func() error { return nil }}
}

func TestNativeJobTree(t *testing.T) {
	c := testCommand(t, "tree")
	if _, err := (executionHost{}).Start(c); err == nil {
		t.Fatal("unprovisioned host")
	}
	job, err := startJob(c, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	stopped := false
	defer func() {
		if !stopped {
			job.Stop(job.Birth())
		}
	}()
	var pid int
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); {
		data, _ := os.ReadFile(filepath.Join(c.Dir, "child.pid"))
		if pid, _ = strconv.Atoi(string(data)); pid > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid <= 0 {
		t.Fatal("descendant not observed")
	}
	child, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(child)
	if err = job.Stop(ports.Birth{PID: job.Birth().PID}); err == nil {
		t.Fatal("wrong creation time")
	}
	if result, _ := syscall.WaitForSingleObject(child, 0); result != syscall.WAIT_TIMEOUT {
		t.Fatal("child not live")
	}
	stopped = true
	if err = job.Stop(job.Birth()); err != nil {
		t.Fatal(err)
	}
	if result, err := syscall.WaitForSingleObject(child, 1000); err != nil || result != syscall.WAIT_OBJECT_0 {
		t.Fatal("residual", result, err)
	}
	t.Log("job active count zero and separate descendant handle signaled")
}

func TestNativeConPTY(t *testing.T) {
	c := testCommand(t, "console")
	term, err := startConsole(c, ports.Size{Rows: 25, Cols: 80}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := term.Stop(term.Birth()); err != nil {
			t.Error(err)
		}
		if err := term.Close(); err != nil {
			t.Error(err)
		}
	}()
	ready := make(chan struct{}, 1)
	output := make(chan string, 1)
	go func() {
		var b bytes.Buffer
		buf := make([]byte, 256)
		for {
			n, err := term.Read(buf)
			b.Write(buf[:n])
			if strings.Contains(b.String(), "终端就绪") {
				select {
				case ready <- struct{}{}:
				default:
				}
			}
			if err != nil {
				if err != io.EOF {
					output <- "non-EOF"
					return
				}
				output <- b.String()
				return
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("console startup timeout")
	case out := <-output:
		t.Fatalf("premature EOF %q", out)
	}
	if err = term.Resize(ports.Size{Rows: 40, Cols: 110}); err != nil {
		t.Fatal(err)
	}
	text := "中文测试\r"
	if n, err := term.Write([]byte(text)); err != nil || n != len(text) {
		t.Fatal(n, err)
	}
	select {
	case <-time.After(5 * time.Second):
		t.Fatal("console exit timeout")
	case s := <-output:
		if !strings.Contains(s, "收到中文测试") {
			t.Fatalf("console output %q", s)
		}
	}
	t.Log("ConPTY resized, UTF-8 input and response confirmed, EOF")
}

func TestNativeProgramGuard(t *testing.T) {
	c := testCommand(t, "wait")
	for _, name := range []string{"relative.exe", filepath.Join(c.Dir, "missing.exe"), filepath.Join(c.Dir, "file.cmd")} {
		if release, err := pinNative(name, false, true); err == nil {
			release()
			t.Fatal("unapproved image")
		}
	}
	file := filepath.Join(c.Dir, "writable.exe")
	if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if release, err := pinNative(file, false, true); err == nil {
		release()
		t.Fatal("writable image")
	}
	c.Check = func() error { return os.ErrPermission }
	if job, err := startJob(c, 0, false); err == nil {
		job.Stop(job.Birth())
		t.Fatal("ignored revocation")
	}
}
