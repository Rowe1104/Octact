package node

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/mcp"
)

const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
const initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`

func TestIntegrationContract(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OCTACT_SETUP_HOME", home)
	_, rt, _ := launch(t)
	status := callJSON(t, rt, "integration_status", map[string]any{})
	bin, _ := os.Executable()
	cmd := status["mcp_command"].([]any)
	if status["binary_path"] != bin || cmd[0] != bin || cmd[1] != "mcp" || status["mcp_http_url"] != "http://"+rt.Addr+"/v2/mcp" {
		t.Fatal(cmd)
	}
	prompt := status["ai_install_prompt"].(string)
	for locale, want := range map[string]string{"en-US": "Standard stdio MCP works standalone", "zh-CN": "标准 stdio MCP 可单独使用"} {
		data := callJSON(t, rt, "integration_status", map[string]any{"locale": locale})
		if !strings.Contains(data["ai_install_prompt"].(string), want) || data["mcp_json_snippet"] != status["mcp_json_snippet"] || data["mcp_toml_snippet"] != status["mcp_toml_snippet"] {
			t.Fatal(locale)
		}
	}
	if callJSON(t, rt, "integration_status", map[string]any{})["ai_install_prompt"] != prompt {
		t.Fatal("locale leaked into later reads")
	}
	for _, bad := range []string{`{"locale":null}`, `{"locale":""}`, `{"locale":"system"}`, `{"locale":true}`, `{"locale":"en-US","other":1}`} {
		if _, err := rt.Call(t.Context(), "ui", "integration_status", json.RawMessage(bad)); err == nil || err.Error() != "ERR_INVALID_PARAMS" {
			t.Fatal(bad, err)
		}
	}
	if !strings.Contains(prompt, bin) || strings.Count(prompt, "\n") >= 5 || !json.Valid([]byte(status["mcp_json_snippet"].(string))) || !strings.Contains(status["mcp_toml_snippet"].(string), "[mcp_servers.octact]") {
		t.Fatal(prompt)
	}
	for key, n := range map[string]int{"skills": 5, "clients": 5, "tools": 24, "prompts": 4, "resources": 4} {
		entries := status[key].([]any)
		if len(entries) != n {
			t.Fatal(key, len(entries))
		}
		for _, entry := range entries {
			fields := map[string]string{"skills": "name title description content", "clients": "id name detected mcp_installed skills_installed config_path skills_dir", "tools": "name category description", "prompts": "name description", "resources": "uri name description"}
			for _, field := range strings.Fields(fields[key]) {
				if entry.(map[string]any)[field] == nil {
					t.Error(key, field)
				}
			}
		}
	}
	if err := os.Mkdir(filepath.Join(home, ".codex"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"setup_apply", "setup_remove"} {
		args := map[string]any{"agent": "codex"}
		if op == "setup_apply" {
			args["install_mcp"] = true
			args["install_skills"] = true
		}
		result := callJSON(t, rt, op, args)["results"].([]any)[0].(map[string]any)
		if result["error"] != "" || result["backup_path"] == nil || result["skills_written"] == nil || result["installed"] != (op == "setup_apply") {
			t.Fatal(result)
		}
		client := callJSON(t, rt, "integration_status", map[string]any{})["clients"].([]any)[2].(map[string]any)
		if client["mcp_installed"] != result["installed"] || client["skills_installed"] != result["installed"] {
			t.Fatal(client)
		}
	}
	if _, err := rt.Call(t.Context(), "cli", "setup_apply", json.RawMessage(`{"agent":"codex","install_mcp":true,"config_path":"bad"}`)); err == nil {
		t.Error("accepted arbitrary path")
	}
}

func TestStreamableHTTP(t *testing.T) {
	_, rt, _ := launch(t)
	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	request := func(method, body, token, origin, version string, want int) string {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, "http://"+rt.Addr+"/v2/mcp", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+token)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if version != "" {
			req.Header.Set("MCP-Protocol-Version", version)
		}
		res, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != want || want == 202 && len(b) > 0 || want == 200 && !json.Valid(b) {
			t.Fatalf("%d: %s %v", res.StatusCode, b, err)
		}
		return string(b)
	}
	request("POST", initialize, "bad", "", "", 401)
	request("POST", initialize, rt.Token, "https://evil.invalid", "", 403)
	request("GET", "", rt.Token, "", "", 405)
	request("POST", initialize, rt.Token, "", "bad", 400)
	if !strings.Contains(request("POST", initialize, rt.Token, "http://"+rt.Addr, "", 200), mcp.Version) {
		t.Error("initialize")
	}
	request("POST", initialized, rt.Token, "", mcp.Version, 202)
	for method, want := range map[string]string{"tools/list": "audit_query", "prompts/list": "cross_host_deploy", "resources/list": "octact://hosts", "resources/templates/list": "uriTemplate"} {
		body := `{"jsonrpc":"2.0","id":2,"method":"` + method + `"}`
		reply := request("POST", body, rt.Token, "", mcp.Version, 200)
		if !strings.Contains(reply, want) || strings.Contains(reply, "connection_code") {
			t.Fatal(reply)
		}
	}
	// Use an ordered slice instead of a map so audited operations deterministically
	// precede octact://audit/recent rather than racing randomized Go map iteration.
	for _, tc := range []struct {
		body string
		want string
	}{
		{`{"method":"tools/call","params":{"name":"shutdown"}}`, "-32602"},
		{`{"method":"resources/read","params":{"uri":"octact://audit/recent"}}`, `"text":"[]"`},
		{`{"method":"resources/read","params":{"uri":"octact://hosts"}}`, "has_display"},
		{`{"method":"resources/read","params":{"uri":"octact://host/local/info"}}`, "memory_bytes"},
		{`{"method":"prompts/get","params":{"name":"multi_host_health_check"}}`, "host_status"},
		{`{"method":"tools/call","params":{"name":"exec","arguments":{"command":"hello"}}}`, "ok:hello"},
		{`{"method":"resources/read","params":{"uri":"octact://audit/recent"}}`, "summary"},
	} {
		reply := request("POST", `{"jsonrpc":"2.0","id":3,`+tc.body[1:], rt.Token, "", mcp.Version, 200)
		if !strings.Contains(reply, tc.want) || strings.Contains(reply, rt.Token) {
			t.Fatal(reply)
		}
	}
	if _, err := rt.Call(t.Context(), "mcp", "shutdown", nil); err == nil {
		t.Fatal("MCP could shut down node")
	}
}

func TestRuntimeStackMarker(t *testing.T) {
	e, rt, _ := launch(t)
	data, err := os.ReadFile(filepath.Join(e.dir, "runtime.json"))
	if err != nil {
		t.Fatal(err)
	}
	if NativeOnly {
		var record struct {
			NativeOnly bool `json:"native_only"`
		}
		if json.Unmarshal(data, &record) != nil || !record.NativeOnly {
			t.Fatal("native runtime marker missing")
		}
	} else if legacy, err := json.Marshal(rt); err != nil || !bytes.Equal(data, legacy) {
		t.Fatal("default runtime format changed")
	}
}

func TestStdioBackends(t *testing.T) {
	remote, peer, _ := launch(t)
	code := callJSON(t, peer, "connection_code", map[string]any{})["code"].(string)
	for _, running := range []bool{false, true} {
		dir := t.TempDir()
		if running {
			node, api, _ := launch(t)
			dir = node.dir
			callJSON(t, api, "hosts_add", map[string]any{"alias": "other", "code": code})
		} else {
			store, err := config.Open(fixture{}, dir)
			if err != nil {
				t.Fatal(err)
			}
			if NativeOnly {
				if err = store.Update(func(c *config.Settings) { c.ListenAddr = "127.0.0.1:0" }); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = store.AddCode(code, "other"); err != nil {
				t.Fatal(err)
			}
			store.Close()
		}
		e := New(fixture{}, dir, "test")
		in, w := io.Pipe()
		out, r := io.Pipe()
		done := make(chan error, 1)
		go func() { defer r.Close(); done <- e.ServeMCP(t.Context(), in, r) }()
		scan := bufio.NewScanner(out)
		send := func(body, contains string) {
			t.Helper()
			if _, err := io.WriteString(w, body+"\n"); err != nil {
				t.Fatal(err)
			}
			if contains != "" && (!scan.Scan() || !bytes.Contains(scan.Bytes(), []byte(contains))) {
				t.Fatalf("%s: %s", body, scan.Text())
			}
		}
		send(initialize, "instructions")
		send(initialized, "")
		send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"host_status","arguments":{"host":"other"}}}`, remote.store.Settings().NodeID)
		send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"exec","arguments":{"command":"local"}}}`, "ok:local")
		var addr string
		if !running {
			send(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"tunnel_open","arguments":{"remote_addr":"127.0.0.1:80"}}}`, "local_addr")
			e.mu.Lock()
			for _, v := range e.tunnels {
				addr = v.localAddr
			}
			e.mu.Unlock()
			send(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"process_start","arguments":{"command":"example"}}}`, "process_id")
			if _, err := os.Stat(filepath.Join(dir, "runtime.json")); !os.IsNotExist(err) {
				t.Fatal("unexpected API")
			}
		}
		w.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(4 * time.Second):
			t.Fatal("stdio still running")
		}
		if running != (e.store == nil) {
			t.Fatal("wrong backend")
		}
		if !running {
			if addr == "" {
				t.Fatal("no tunnel")
			}
			ln, err := net.Listen("tcp4", addr)
			if err != nil {
				t.Fatal(err)
			}
			ln.Close()
			for _, v := range e.procs {
				if v.proc.Running() {
					t.Error("orphaned process")
				}
			}
		}
	}
}

func TestDesktopSetupFailureAudit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OCTACT_SETUP_HOME", home)
	e, rt, _ := launch(t)
	raw, err := rt.Call(t.Context(), "ui", "setup_apply", json.RawMessage(`{"agent":"cursor","install_skills":true,"install_mcp":true}`))
	if err != nil || !bytes.Contains(raw, []byte("ERR_NOT_DETECTED")) {
		t.Fatal(string(raw), err)
	}
	events, err := e.log.Query(audit.Filter{OnlyFailures: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Source == "ui" && event.Action == "setup_apply" && event.ErrorCode == "ERR_NOT_DETECTED" {
			return
		}
	}
	t.Fatal("missing setup failure in audit")
}
