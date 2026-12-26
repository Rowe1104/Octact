package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"octact/core/app"
	"octact/core/ports"
)

type integrationHost struct {
	platform
	approve bool
	before  func()
	fail    int
}

func (h *integrationHost) Review(context.Context, string, string) bool {
	if h.before != nil {
		h.before()
		h.before = nil
	}
	return h.approve
}
func (h *integrationHost) Publish(from, to ports.Entry, backup string) error {
	if h.fail == 2 {
		return os.ErrPermission
	}
	e := h.platform.Publish(from, to, backup)
	if h.fail != 0 && e == nil {
		if h.fail == 1 {
			h.fail = 0
		} else {
			h.fail = 2
		}
		return os.ErrPermission
	}
	return e
}

func TestIntegrateIsolated(t *testing.T) {
	for client, path := range map[string]string{"claude-code": ".claude.json", "codex": ".codex/config.toml", "cursor": ".cursor/mcp.json", "antigravity": ".gemini/config/mcp_config.json", "windsurf": ".codeium/windsurf/mcp_config.json"} {
		t.Run(client, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("OCTACT_INTEGRATION_HOME", home)
			file := filepath.Join(home, path)
			h := &integrationHost{}
			if e := os.MkdirAll(filepath.Dir(file), 0700); e != nil {
				t.Fatal(e)
			}
			state := filepath.Join(home, ".octact")
			if e := h.Secure(state); e != nil {
				t.Fatal(e)
			}
			write := func(path, s string) {
				if e := os.WriteFile(path, []byte(s), 0600); e != nil {
					t.Fatal(e)
				}
			}
			read := func() string {
				b, e := os.ReadFile(file)
				if e != nil {
					t.Fatal(e)
				}
				return string(b)
			}
			run := func(mode, want string) obj {
				t.Helper()
				var out, diag bytes.Buffer
				n := app.Execute(t.Context(), h, []string{"integrate", "--target", client, "--" + mode, "--json"}, io.NopCloser(strings.NewReader("")), &out, &diag)
				var r obj
				if json.Unmarshal(out.Bytes(), &r) != nil || diag.Len() != 0 || strings.Contains(out.String(), "private-key-value") {
					t.Fatal("envelope")
				}
				if want != "" {
					if n == 0 || r["error"].(obj)["message"] != want {
						t.Fatal(mode, want, r)
					}
					t.Log(mode, want)
					return nil
				}
				if n != 0 {
					t.Fatal(mode, r)
				}
				t.Log(mode, r["result"])
				return r["result"].(obj)
			}
			base := " { \"unrelated\": \"private-key-value\", \"mcpServers\": {\"other\":{\"command\":\"other\"}} }\n"
			unknown := "{\"version\":999}"
			if client == "codex" {
				base = "# comment\nunrelated = 'private-key-value'\n[mcp_servers.other]\ncommand='other'\n"
				unknown = "version=999"
			}
			write(file, unknown)
			run("preview", "ERR_VERSION")
			write(file, "[")
			run("preview", "ERR_PARSE")
			write(file, base)
			if run("preview", "")["conflict"] != false || read() != base {
				t.Fatal("preview")
			}
			run("apply", "ERR_SCOPE_DENIED")
			write(filepath.Join(state, "integrations.json"), encode(obj{"version": 1, "clients": obj{client: true}}))
			run("apply", "ERR_SCOPE_DENIED")
			h.approve = true
			h.before = func() { write(file, base+"\n") }
			run("apply", "ERR_REQUEST_CONFLICT")
			if read() != base+"\n" {
				t.Fatal("concurrent edit")
			}
			write(file, base)
			if run("apply", "")["changed"] != true {
				t.Fatal("apply")
			}
			applied := read()
			if !strings.Contains(applied, "private-key-value") || !strings.Contains(applied, "other") || !strings.Contains(applied, "octact") {
				t.Fatal("lost user key")
			}
			if run("apply", "")["changed"] != false || read() != applied {
				t.Fatal("repeat")
			}
			user := strings.Replace(applied, "\"mcp\"", "\"custom\"", 1)
			write(file, user)
			run("remove", "ERR_REQUEST_CONFLICT")
			if read() != user {
				t.Fatal("user edit")
			}
			write(file, applied)
			if run("remove", "")["changed"] != true || read() != base {
				t.Fatal("restore")
			}
			saved := file + ".original"
			if e := os.Rename(file, saved); e != nil {
				t.Fatal(e)
			}
			if e := os.Symlink(saved, file); e != nil {
				t.Log("file symlink creation unavailable, exercising NTFS junction", e)
				if err := exec.CommandContext(t.Context(), filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), "/d", "/c", "mklink", "/J", file, t.TempDir()).Run(); err != nil {
					t.Fatal(err)
				}
			}
			run("preview", "ERR_POLICY_PATH_DENIED")
			if os.Remove(file) != nil || os.Rename(saved, file) != nil {
				t.Fatal("link cleanup")
			}
			h.fail = 1
			run("apply", "ERR_IO")
			if read() != base {
				t.Fatal("rollback")
			}
			h.fail = 3
			run("apply", "ERR_ROLLBACK")
		})
	}
}
