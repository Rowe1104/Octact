package main

import (
	"context"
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
