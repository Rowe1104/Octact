package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"octact/core/ports"
)

func TestLinuxRelativeExecutableUsesRequestedCwd(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho cwd-exec-ok:$1\n"
	appPath := filepath.Join(dir, "app")
	toolPath := filepath.Join(binDir, "tool")
	if err := os.WriteFile(appPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	gotApp, err := lookPathUnix("./app", dir)
	if err != nil || gotApp != appPath {
		t.Fatalf("lookPathUnix(./app, dir) = %q, %v (want %q)", gotApp, err, appPath)
	}
	gotTool, args, err := buildUnixCommand("", []string{"bin/tool", "arg1"}, dir)
	if err != nil || gotTool != toolPath || len(args) != 2 || args[1] != "arg1" {
		t.Fatalf("buildUnixCommand(bin/tool, dir) = %q, %v, %v", gotTool, args, err)
	}

	// Real Exec and StartProcess must resolve relative argv[0] against req.Cwd.
	p := platform{}
	res, err := p.Exec(t.Context(), ports.ExecRequest{
		Argv: []string{"./bin/tool", "from-exec"},
		Cwd:  dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || !strings.Contains(string(res.Stdout), "cwd-exec-ok:from-exec") {
		t.Fatalf("Exec relative argv in Cwd failed: %+v (%q)", res, string(res.Stdout))
	}

	mp, err := p.StartProcess(ports.ProcessRequest{
		Argv: []string{"./app", "from-proc"},
		Cwd:  dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	<-mp.Done()
	if !strings.Contains(string(mp.Output()), "cwd-exec-ok:from-proc") {
		t.Fatalf("StartProcess relative argv in Cwd output mismatch: %q", string(mp.Output()))
	}
}
