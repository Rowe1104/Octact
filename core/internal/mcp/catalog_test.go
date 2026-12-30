package mcp

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"octact/core/internal/protocol"
	"octact/skills"
)

func TestCatalogAndExamples(t *testing.T) {
	names := strings.Fields("hosts_list host_status exec fs_list fs_read fs_write fs_transfer log_tail process_list process_start process_kill pty_open pty_io pty_close tunnel_open tunnel_list tunnel_close gui_windows gui_snapshot gui_capture gui_ocr gui_act gui_wait audit_query")
	listed := lists["tools/list"]["tools"].([]object)
	if len(listed) != 24 {
		t.Fatal(len(listed))
	}
	for i, entry := range listed {
		schema := entry["inputSchema"].(object)
		if entry["name"] != names[i] || schema["additionalProperties"] != false || schema["properties"].(object)["host"].(object)["default"] != "local" {
			t.Fatal(entry)
		}
		if entry["name"] == "gui_ocr" && entry["annotations"].(object)["readOnlyHint"] != true {
			t.Fatal("missing read-only hint")
		}
		for k, field := range schema["properties"].(object) {
			if field.(object)["type"] == "object" {
				t.Error("nested parameter", entry["name"], k)
			}
		}
	}
	used := map[string]bool{}
	for _, skill := range skills.All() {
		for i, s := range strings.Split(skill.Content, "\x60") {
			if i%2 == 0 || strings.HasPrefix(s, "octact ") {
				continue
			}
			name, data, _ := strings.Cut(s, " ")
			args, err := protocol.ParseObject([]byte(data))
			tool := lookup(name)
			if err != nil || tool == nil || !normalize(tool, args) {
				t.Errorf("%s invalid example %s", skill.Name, s)
			}
			used[name] = true
		}
	}
	for _, n := range names {
		if !used[n] {
			t.Error("missing example", n)
		}
	}
}

func TestEmbeddedOCRExamplesPinSameTarget(t *testing.T) {
	var modes []string
	for _, skill := range skills.All() {
		if skill.Name != "octact-computer-use" {
			continue
		}
		for i, s := range strings.Split(skill.Content, "\x60") {
			if i%2 == 0 {
				continue
			}
			data, ok := strings.CutPrefix(s, "gui_ocr ")
			if !ok {
				continue
			}
			req, valid := protocol.ParseGUIOCR([]byte(data))
			if !valid || req.Host != "win" || req.Window != "42" || req.PID != 810 {
				t.Errorf("unexpected OCR example target: %s", s)
			}
			modes = append(modes, req.Mode)
		}
	}
	if !reflect.DeepEqual(modes, []string{"basic", "enhanced", "auto"}) {
		t.Fatal(modes)
	}
}

func TestRPC(t *testing.T) {
	var called string
	var input object
	send := func(method string, params object, wantError bool) object {
		t.Helper()
		called = ""
		data, _ := json.Marshal(object{"jsonrpc": "2.0", "id": 123, "method": method, "params": params})
		out := Respond(t.Context(), data, "test", func(_ context.Context, source, action string, args json.RawMessage) (json.RawMessage, error) {
			if source != "mcp" {
				t.Error(source)
			}
			called = action
			input = nil
			if err := json.Unmarshal(args, &input); err != nil {
				t.Error(err)
			}
			return json.RawMessage(`{"ok":true}`), nil
		})
		var msg object
		if json.Unmarshal(out, &msg) != nil || msg["id"] != float64(123) || (msg["error"] != nil) != wantError {
			t.Fatalf("%s %s: %s", method, data, out)
		}
		if wantError && called != "" {
			t.Fatalf("unexpected dispatch %s", called)
		}
		r, _ := msg["result"].(object)
		return r
	}
	for method, key := range map[string]string{"resources/list": "resources", "resources/templates/list": "resourceTemplates", "prompts/list": "prompts", "tools/list": "tools"} {
		entries := send(method, object{}, false)[key].([]any)
		if len(entries) != map[string]int{"resources": 3, "resourceTemplates": 1, "prompts": 4, "tools": 24}[key] {
			t.Error(method, entries)
		}
	}
	for uri, action := range map[string]string{"octact://hosts": "hosts_list", "octact://host/one%20two/info": "host_status", "octact://audit/recent": "audit_query"} {
		r := send("resources/read", object{"uri": uri}, false)
		if called != action || r["contents"].([]any)[0].(object)["uri"] != uri {
			t.Error(uri, r)
		}
		if action == "hosts_list" && input["ping"] != true || action == "audit_query" && input["limit"] != float64(50) || action == "host_status" && input["host"] != "one two" {
			t.Error(input)
		}
	}
	for _, uri := range []string{"octact://host/a%2Fb/info", "octact://host//info", "file:///config", "octact://settings"} {
		send("resources/read", object{"uri": uri}, true)
	}
	for _, p := range prompts {
		fields, _ := p["arguments"].([]object)
		args := object{}
		for _, field := range fields {
			args[field["name"].(string)] = "sample"
		}
		r := send("prompts/get", object{"name": p["name"], "arguments": args}, false)
		if len(r["messages"].([]any)) != 1 {
			t.Error(r)
		}
		args["extra"] = "bad"
		send("prompts/get", object{"name": p["name"], "arguments": args}, true)
	}
	send("prompts/get", object{"name": "remote_debug_service"}, true)
	for _, name := range strings.Fields("connection_code reset_token shutdown settings settings_update hosts_add hosts_delete integration_status setup_apply setup_remove audit_export mcp") {
		send("tools/call", object{"name": name}, true)
	}
	for name, args := range map[string]object{"exec": {"command": "x", "argv": []string{"x"}}, "fs_read": {"path": "x", "limit": 4194305}, "hosts_list": {"host": "remote"}, "pty_io": {"pty_id": "x", "rows": 1}, "fs_write": {"path": "file", "content": "x", "mode": "oops"}, "gui_act": {"action": "click"}, "host_status": {"foo": true}} {
		send("tools/call", object{"name": name, "arguments": args}, true)
	}
	for _, bad := range []object{
		{"action": "activate", "window": "42"},
		{"action": "activate", "window": "042", "pid": 810},
		{"action": "activate", "window": "Paint", "pid": 810},
		{"action": "activate", "window": "42", "pid": 810, "ref": "a"},
		{"action": "activate", "window": "42", "pid": 810, "x": 0, "y": 1},
	} {
		send("tools/call", object{"name": "gui_act", "arguments": bad}, true)
	}
	send("tools/call", object{"name": "gui_act", "arguments": object{"action": "activate", "window": "42", "pid": 810}}, false)
	for _, bad := range []object{
		{"window": "42", "pid": 810, "mode": "cloud"}, {"window": "42", "pid": 810, "mode": nil}, {"window": "42"}, {"pid": 810}, {"pid": 810, "window": "42", "region": []int{0, 0, 1}}, {"pid": 810, "window": "42", "language": "auto"},
		{"pid": 810, "window": "42", "file": "private.png"}, {"pid": 810, "window": "42", "timeout_ms": 0},
	} {
		send("tools/call", object{"name": "gui_ocr", "arguments": bad}, true)
	}
	const check = "0123456789abcdef0123456789abcdef"
	send("tools/call", object{"name": "gui_wait", "arguments": object{"window": "42", "pid": 810, "foreground_check": check}}, false)
	for _, bad := range []object{
		{"window": "Paint", "pid": 810, "foreground_check": check},
		{"window": "42", "foreground_check": check},
		{"window": "42", "pid": 810, "text": "x", "foreground_check": check},
		{"window": "42", "pid": 810, "foreground_check": "untrusted"},
	} {
		send("tools/call", object{"name": "gui_wait", "arguments": bad}, true)
	}
	for _, bad := range []object{
		{"argv": []string{"app"}, "visible": true, "foreground": true},
		{"host": " ", "argv": []string{"app"}, "visible": true, "foreground": true},
		{"host": "local", "argv": []string{"app"}, "visible": false, "foreground": true},
		{"host": "local", "command": "app", "visible": true, "foreground": true},
	} {
		send("tools/call", object{"name": "process_start", "arguments": bad}, true)
	}
	send("tools/call", object{"name": "process_start", "arguments": object{"argv": []string{"app"}, "foreground": false}}, false)
	if _, has := input["foreground"]; has {
		t.Fatal(input)
	}
	for _, name := range []string{"process_start", "exec", "pty_open"} {
		send("tools/call", object{"name": name, "arguments": object{"host": "local", "argv": []string{"app"}, "foreground": true, "visible": true}}, name != "process_start")
		if name == "process_start" && input["foreground"] != true {
			t.Fatal(input)
		}
		send("tools/call", object{"name": name, "arguments": object{"command": "app", "visible": true}}, true)
		send("tools/call", object{"name": name, "arguments": object{"argv": []string{"app"}, "visible": true}}, name != "process_start")
		if name == "process_start" && input["visible"] != true {
			t.Fatal(input)
		}
	}
	send("tools/call", object{"name": "process_start", "arguments": object{"argv": []string{"app"}, "visible": false}}, false)
	if _, has := input["visible"]; has {
		t.Fatal(input)
	}
	send("tools/call", object{"name": "pty_io", "arguments": object{"pty_id": "x", "rows": 12, "cols": 42}}, false)
	if !reflect.DeepEqual(input["resize"], object{"rows": 12.0, "cols": 42.0}) {
		t.Error(input)
	}
}

func TestFlatEnvironment(t *testing.T) {
	args := object{"argv": []any{"app"}, "env": []any{"K=v=1", "EMPTY="}}
	if !normalize(lookup("exec"), args) || !reflect.DeepEqual(args["env"], map[string]string{"K": "v=1", "EMPTY": ""}) {
		t.Fatal(args)
	}
	for _, env := range [][]any{{"bad"}, {"=value"}, {"x=one", "x=two"}} {
		if normalize(lookup("exec"), object{"command": "test", "env": env}) {
			t.Fatal(env)
		}
	}
}
