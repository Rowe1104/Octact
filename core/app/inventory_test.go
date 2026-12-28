package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"octact/core/internal/localapi"
	"octact/core/ports"
)

type loopbackHost struct{ ports.Host }

func (loopbackHost) CheckFile(string) error    { return nil }
func (loopbackHost) Replace(a, b string) error { return os.Rename(a, b) }

func TestExecuteCommands(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	t.Setenv("OCTACT_SETUP_HOME", home)
	t.Setenv("OCTACT_HOME", dir)
	h := loopbackHost{}
	run := func(want string, args ...string) {
		t.Helper()
		var out, diag bytes.Buffer
		if rc := Execute(t.Context(), h, args, io.NopCloser(strings.NewReader("")), &out, &diag); rc != 0 || !strings.Contains(out.String(), want) {
			t.Fatalf("%q: %d %s %s", args, rc, out.String(), diag.String())
		}
	}
	run("reset-token", "--help")
	run("claude-code", "setup", "--list")
	run("hosts_list", "setup", "--prompt")
	run(`"skills_written":5`, "setup", "--skills-dir", filepath.Join(home, "export"))
	run(`"installed":true`, "setup", "--agent", "cursor")
	run(`"installed":false`, "setup", "--remove", "cursor")
	srv, err := localapi.Start(t.Context(), h, dir, "test", func(_ context.Context, source, action string, body json.RawMessage) (any, error) {
		if source != "cli" {
			t.Error(source)
		}
		return map[string]any{"action": action, "args": body}, nil
	}, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close(context.Background())
	run("hosts_list", "hosts", "list")
	run("host_status", "status", "alpha")
	run(`"host":"beta"`, "exec", "--host", "beta", "date")
	run("audit_query", "audit", "--limit", "10")
	run("reset_token", "reset-token")
	run(`"command":"date"`, "v2", "exec", `{"command":"date"}`)
}

func TestMCPInstanceDirFlag(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OCTACT_HOME", t.TempDir())
	h := loopbackHost{}
	srv, err := localapi.Start(t.Context(), h, dir, "test", func(_ context.Context, source, action string, body json.RawMessage) (any, error) {
		if source != "mcp" {
			t.Errorf("expected source=mcp, got %q", source)
		}
		return map[string]any{"action": action, "args": body}, nil
	}, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close(context.Background())

	mcpIn := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"exec","arguments":{"command":"from-instance"}}}` + "\n"
	var mcpOut, mcpDiag bytes.Buffer
	rc := Execute(t.Context(), h, []string{"mcp", "--instance-dir", dir}, io.NopCloser(strings.NewReader(mcpIn)), &mcpOut, &mcpDiag)
	if rc != 0 || !strings.Contains(mcpOut.String(), "from-instance") {
		t.Fatalf("mcp --instance-dir failed: rc=%d out=%s diag=%s", rc, mcpOut.String(), mcpDiag.String())
	}
}
