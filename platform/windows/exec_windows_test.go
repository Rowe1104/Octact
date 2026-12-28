package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"octact/core/ports"
)

func TestWindowsExecAndTimeout(t *testing.T) {
	p := platform{}
	res, err := p.Exec(t.Context(), ports.ExecRequest{
		Command: "echo hello-octact",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || !strings.Contains(string(res.Stdout), "hello-octact") {
		t.Fatalf("unexpected exec result: %+v (%q)", res, string(res.Stdout))
	}

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	timed, err := p.Exec(ctx, ports.ExecRequest{
		Command: "ping -n 10 127.0.0.1 >nul",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !timed.TimedOut {
		t.Fatalf("expected TimedOut=true, got %+v", timed)
	}
}

func TestWindowsRelativeExecutableUsesRequestedCwd(t *testing.T) {
	selfExe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	toolPath := filepath.Join(binDir, "tool.exe")
	in, err := os.Open(selfExe)
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(toolPath)
	if err != nil {
		in.Close()
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		in.Close()
		out.Close()
		t.Fatal(err)
	}
	in.Close()
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}

	got, err := resolveWinExe("./bin/tool", dir)
	if err != nil || !strings.EqualFold(got, toolPath) {
		t.Fatalf("resolveWinExe(./bin/tool, dir) = %q, %v (want %q)", got, err, toolPath)
	}
	got2, _, err := buildWinCommand("", []string{`bin\tool.exe`, "-test.list", "^$"}, dir)
	if err != nil || !strings.EqualFold(got2, toolPath) {
		t.Fatalf("buildWinCommand(bin\\tool.exe, dir) = %q, %v (want %q)", got2, err, toolPath)
	}
	if _, err := resolveWinExe("./bin/tool.exe", ""); err == nil {
		t.Fatal("expected relative lookup without Cwd to fail")
	}

	p := platform{}
	res, err := p.Exec(t.Context(), ports.ExecRequest{
		Argv: []string{"./bin/tool.exe", "-test.list", "TestWindowsExecAndTimeout"},
		Cwd:  dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || !strings.Contains(string(res.Stdout), "TestWindowsExecAndTimeout") {
		t.Fatalf("Exec relative argv in Cwd failed: %+v (%q)", res, string(res.Stdout))
	}

	mp, err := p.StartProcess(ports.ProcessRequest{
		Argv: []string{"./bin/tool.exe", "-test.list", "TestWindowsExecAndTimeout"},
		Cwd:  dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-mp.Done():
	case <-time.After(5 * time.Second):
		_ = mp.Kill(true)
		t.Fatal("StartProcess relative argv timed out")
	}
	if !strings.Contains(string(mp.Output()), "TestWindowsExecAndTimeout") {
		t.Fatalf("StartProcess relative argv output mismatch: %q", string(mp.Output()))
	}

	pty, err := p.OpenPTY(ports.PTYRequest{
		Argv: []string{"./bin/tool.exe", "-test.list", "^$"},
		Cwd:  dir,
		Rows: 24,
		Cols: 80,
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-pty.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("OpenPTY relative argv timed out")
	}
	_ = pty.Close()
}
