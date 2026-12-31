package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

const statusInit = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"test","version":"1"},"capabilities":{}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
`

func TestStatusDiscoveryAndDispatch(t *testing.T) {
	var in, out bytes.Buffer
	in.WriteString(statusInit)
	id := 1
	send := func(method string, params object) {
		id++
		if err := json.NewEncoder(&in).Encode(object{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
	}
	for _, method := range []string{"tools/list", "resources/list", "resources/templates/list", "prompts/list"} {
		send(method, object{})
	}
	send("prompts/get", object{"name": "multi_host_health_check"})
	send("resources/read", object{"uri": "octact://hosts"})
	send("resources/read", object{"uri": "octact://host/%E4%B9%99%20%F0%9F%90%99/info"})
	for _, uri := range []string{computerUseURI, "octact://audit/recent", "octact://host/%FF/info"} {
		send("resources/read", object{"uri": uri})
	}
	send("prompts/get", object{"name": "remote_debug_service", "arguments": object{"host": "local", "service_or_log": "service"}})
	for _, name := range strings.Fields("exec fs_transfer tunnel_list pty_open gui_windows audit_query connection_code reset_token shutdown settings hosts_add hosts_delete setup_apply mcp") {
		send("tools/call", object{"name": name})
	}
	send("tools/call", object{"name": "host_status", "arguments": object{"host": false}})
	err := ServeStatus(t.Context(), io.NopCloser(&in), &out, "test", func(_ context.Context, source, name string, data json.RawMessage) (json.RawMessage, error) {
		if source != "mcp" || (name != "hosts_list" || string(data) != `{"ping":false}`) && (name != "host_status" || string(data) != `{"host":"乙 🐙"}`) {
			t.Errorf("unexpected dispatch %s", name)
		}
		return json.RawMessage(`{}`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != id {
		t.Fatalf("got %d frames, want %d", len(lines), id)
	}
	want := map[int][]string{2: {"tools", "hosts_list", "host_status"}, 3: {"resources", "hosts"}, 4: {"resourceTemplates", "host_info"}, 5: {"prompts", "multi_host_health_check"}}
	seen := map[int]bool{}
	for _, line := range lines {
		var msg struct {
			ID     int
			Result object
			Error  struct{ Code int }
		}
		if json.Unmarshal([]byte(line), &msg) != nil || msg.ID < 1 || msg.ID > id || seen[msg.ID] {
			t.Fatal("invalid frame")
		}
		seen[msg.ID] = true
		if msg.ID <= 8 {
			if msg.Result == nil || strings.Contains(line, "gui_") || strings.Contains(line, "fs_transfer") {
				t.Fatal(line)
			}
			if names := want[msg.ID]; names != nil {
				entries := msg.Result[names[0]].([]any)
				if len(entries) != len(names)-1 {
					t.Fatal(line)
				}
				for i, entry := range entries {
					if entry.(object)["name"] != names[i+1] {
						t.Fatal(line)
					}
				}
			}
		} else if msg.ID <= 11 && msg.Error.Code != -32002 || msg.ID > 11 && msg.Error.Code != -32602 {
			t.Fatal(line)
		}
	}
}

func TestLANFileScope(t *testing.T) {
	entries := fileLists["tools/list"]["tools"].([]object)
	if len(entries) != 3 || entries[2]["name"] != "fs_transfer" || entries[2]["annotations"] != nil {
		t.Fatal("wrong file profile")
	}
	for _, name := range []string{"exec", "gui_act", "fs_read", "fs_write", "audit_query", "shutdown", "hosts_add"} {
		if lanFiles.lookup(name) != nil {
			t.Errorf("exposed %s", name)
		}
	}
	spec := lanFiles.lookup("fs_transfer")
	p := object{"from_host": "local", "from_path": "样本", "to_host": "lab", "to_path": "/srv/inbox"}
	if !normalize(spec, p) {
		t.Fatal("valid transfer rejected")
	}
	for key, v := range p {
		delete(p, key)
		if normalize(spec, p) {
			t.Error("accepted missing", key)
		}
		p[key] = v
	}
	p["host"] = "lab"
	if normalize(spec, p) || status.lookup("fs_transfer") != nil {
		t.Fatal("unexpected shorthand or read-only transfer")
	}
}

func TestLANExecScope(t *testing.T) {
	entries := execLists["tools/list"]["tools"].([]object)
	if len(entries) != 3 || entries[0]["name"] != "hosts_list" || entries[1]["name"] != "host_status" || entries[2]["name"] != "exec" || entries[2]["annotations"] != nil {
		t.Fatal("unexpected exec catalog")
	}
	spec := lanExec.lookup("exec")
	if spec.schema["properties"].(object)["host"].(object)["default"] != nil || lookup("exec").schema["properties"].(object)["host"].(object)["default"] != "local" {
		t.Fatal("shared schema mutated or local default exposed")
	}
	for _, args := range []object{{"command": "ok"}, {"host": "local", "command": "ok"}, {"host": "lab", "argv": []any{"a"}, "command": "ok"}, {"host": "lab", "command": "ok", "env": []any{"KEY=x", "KEY=y"}}} {
		if normalize(spec, args) {
			t.Fatal("invalid command accepted")
		}
	}
	if !normalize(spec, object{"host": "lab", "argv": []any{"a", ""}}) || !normalize(lookup("exec"), object{"command": "ok"}) {
		t.Fatal("valid exec rejected")
	}
}

func TestStatusExplicitCancellation(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	var out bytes.Buffer
	done := make(chan error, 1)
	started := make(chan struct{})
	go func() {
		done <- ServeStatus(t.Context(), r, &out, "test", func(ctx context.Context, _, _ string, _ json.RawMessage) (json.RawMessage, error) {
			close(started)
			<-ctx.Done()
			if context.Cause(ctx) != ExplicitCancel {
				t.Error("missing explicit cancellation")
			}
			return nil, ctx.Err()
		})
	}()
	if _, err := io.WriteString(w, statusInit+`{"jsonrpc":"2.0","id":"慢","method":"tools/call","params":{"name":"host_status"}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("not started")
	}
	if _, err := io.WriteString(w, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"慢"}}
{"jsonrpc":"2.0","id":3,"method":"ping"}
`); err != nil {
		t.Fatal(err)
	}
	w.Close()
	select {
	case err := <-done:
		if err != nil || strings.Contains(out.String(), "慢") || !strings.Contains(out.String(), `"id":3`) {
			t.Fatal("unexpected cancellation response", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stdio did not exit")
	}
}
