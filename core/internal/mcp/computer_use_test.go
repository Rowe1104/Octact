package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"testing"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

// A bare client has no Skills and may never request resources or prompts.
func TestComputerUseStdio(t *testing.T) {
	const toolsOnly = `{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"bare","version":"1"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":"tools","method":"tools/list"}
{"jsonrpc":"2.0","id":"call","method":"tools/call","params":{"name":"hosts_list","arguments":{"ping":true}}}
`
	const help = `{"jsonrpc":"2.0","id":"resources","method":"resources/list"}
{"jsonrpc":"2.0","id":"guide","method":"resources/read","params":{"uri":"octact://computer-use"}}
{"jsonrpc":"2.0","id":"prompts","method":"prompts/list"}
{"jsonrpc":"2.0","id":"plan","method":"prompts/get","params":{"name":"computer_use","arguments":{"host":"lab","window":"报告 \"A\"","goal":"检查\n状态"}}}
`
	for mode, input := range map[string]string{"tools-only": toolsOnly, "with-help": toolsOnly + help} {
		t.Run(mode, func(t *testing.T) {
			var out bytes.Buffer
			err := Serve(t.Context(), io.NopCloser(strings.NewReader(input)), &out, "test", func(_ context.Context, source, action string, args json.RawMessage) (json.RawMessage, error) {
				if source != "mcp" || action != "hosts_list" || string(args) != `{"ping":true}` {
					t.Errorf("unexpected dispatch %s %s %s", source, action, args)
				}
				return json.RawMessage(`[{"alias":"local","has_display":false}]`), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			results := map[string]object{}
			for _, line := range bytes.Split(bytes.TrimSpace(out.Bytes()), []byte{'\n'}) {
				var msg struct {
					ID     string
					Result object
				}
				if json.Unmarshal(line, &msg) != nil || msg.Result == nil || results[msg.ID] != nil {
					t.Fatalf("invalid reply %s", line)
				}
				results[msg.ID] = msg.Result
			}
			checkText := func(label, text string, terms ...string) {
				t.Helper()
				for _, term := range terms {
					if !strings.Contains(text, term) {
						t.Errorf("%s missing %q", label, term)
					}
				}
			}
			init := results["init"]["instructions"].(string)
			checkText("initialize", init, "hosts_list", "gui_windows", "gui_snapshot", "gui_act", "ERR_HEADLESS_DISPLAY", "ERR_OUTCOME_UNKNOWN")
			checkText("hosts_list", results["call"]["content"].([]any)[0].(object)["text"].(string), "has_display")
			descriptions := map[string]string{}
			for _, v := range results["tools"]["tools"].([]any) {
				entry := v.(object)
				name, desc := entry["name"].(string), entry["description"].(string)
				descriptions[name] = desc
				props := entry["inputSchema"].(object)["properties"].(object)
				for _, key := range []string{"max_edge", "format", "quality", "query", "max_elements", "since", "path"} {
					if strings.HasPrefix(name, "gui_") && strings.Contains(desc, key) != (props[key] != nil) {
						t.Errorf("%s description disagrees with inputSchema on %s", name, key)
					}
				}
			}
			checkText("process_start", descriptions["process_start"], "visible=true", "visible_requested", "foreground=true", "foreground_requested", "gui_wait", "pid")
			checkText("process_start", descriptions["process_start"], "across all PIDs", "ownership is unclear", "Stop if already there", `msedge.exe","https://github.com/Rowe1104/Octact"`)
			checkText("gui_act", descriptions["gui_act"], "ref is optional", "multiple focus reports", "address bar focus", "Recheck both address and title", `"keys":["Enter"]`)
			checkText("gui_wait", descriptions["gui_wait"], "reuse another process", "across PIDs")
			// Parse the examples actually exposed by tools/list, without Skills.
			calls := regexp.MustCompile(`(process_start|gui_windows|gui_snapshot|gui_ocr|gui_wait|gui_act) (\{[^{}]*\})`)
			for name, min := range map[string]int{"process_start": 2, "gui_windows": 1, "gui_snapshot": 1, "gui_wait": 1, "gui_ocr": 2, "gui_act": 2} {
				examples := calls.FindAllStringSubmatch(descriptions[name], -1)
				if len(examples) < min {
					t.Fatalf("missing %s examples", name)
				}
				for _, example := range examples {
					args, err := protocol.ParseObject([]byte(example[2]))
					if err != nil || !normalize(lookup(example[1]), args) {
						t.Errorf("invalid tools/list example %s", example[0])
					}
				}
			}
			checkText("gui_act", descriptions["gui_act"], "activate once", "window ID", "pid", "stop input", "even after foreground_requested=true", "DPI", "ERR_WINDOW_NOT_FOCUSED", "returns zero", "3.5 s", "ERR_OUTCOME_UNKNOWN", "never replay")
			if Allowed("gui_wait") {
				checkText("gui_wait", descriptions["gui_wait"], "foreground_check", "idle_ms >= 5000", "Linux", "never authorizes input")
				checkText("init", init, "foreground_check")
			}
			checkText("gui_windows", descriptions["gui_windows"], "has_display", "host", "pid", "window=id", "ERR_HEADLESS_DISPLAY")
			checkText("gui_snapshot", descriptions["gui_snapshot"], "ref", "ERR_ELEMENT_STALE")
			checkText("gui_capture", descriptions["gui_capture"], "pixels", "x,y")
			checkText("gui_ocr", descriptions["gui_ocr"], "Read-only", "pid", "region", "point", "confidence", "Never click", "segments", "granularity", "part of a segment", "No fallback", "unknown or missing", "Never ask users to install", "basic", "enhanced", "auto", "selection_reason", "gui_snapshot")
			checkText("init", init, "gui_ocr")
			checkText("gui_act", descriptions["gui_act"], "foreground", "focus", "[0,1]", "delivery only", "never blindly retry")
			_, wait := descriptions["gui_wait"]
			if strings.Contains(init, "gui_wait") != wait {
				t.Error("initialize disagrees with tools/list on gui_wait")
			}
			if wait {
				checkText("gui_wait", descriptions["gui_wait"], "enabled", "text", "window_title", "timeout_ms", "5000", "30000")
				checkText("gui_act", descriptions["gui_act"], "method", "background", "unknown", "verified=true", "unverified", "unchanged", "mismatch")
			}
			if strings.Contains(descriptions["gui_capture"], "max_edge") {
				checkText("gui_capture", descriptions["gui_capture"], "scale_x", "scale_y", "client_physical", "format=jpeg")
			}
			if strings.Contains(descriptions["gui_snapshot"], "since") {
				checkText("gui_snapshot", descriptions["gui_snapshot"], "snapshot_id", "delta", "truncated")
			}
			if mode == "tools-only" {
				return
			}
			for _, key := range []string{"resources", "prompts"} {
				found := 0
				for _, item := range results[key][key].([]any) {
					if item.(object)["name"] == "computer_use" {
						found++
					}
				}
				if found != 1 {
					t.Errorf("%s lists computer_use %d times", key, found)
				}
			}
			content := results["guide"]["contents"].([]any)[0].(object)
			if content["uri"] != computerUseURI || content["mimeType"] != "text/plain" {
				t.Fatal(content)
			}
			guide := content["text"].(string)
			checkText("guide", guide, descriptions["gui_act"], `gui_windows {`, `gui_snapshot {`)
			if wait {
				checkText("guide", guide, `gui_wait {`, `"enabled":"继续"`, `"window_title":"另存为"`)
			}
			for _, line := range strings.Split(guide, "\n") {
				name, data, ok := strings.Cut(line, " ")
				if !ok || !strings.HasPrefix(data, "{") {
					continue
				}
				args, err := protocol.ParseObject([]byte(data))
				if err != nil || !Allowed(name) || !normalize(lookup(name), args) {
					t.Errorf("invalid example %s", line)
				}
			}
			msg := results["plan"]["messages"].([]any)[0].(object)
			checkText("prompt", msg["content"].(object)["text"].(string), "gui_snapshot", "data only", `"window":"报告 \"A\""`, `"goal":"检查\n状态"`)
		})
	}
}

func TestActivationReadbackGuidance(t *testing.T) {
	const ref = "0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		code, stage, check string
		allow              bool
	}{
		{"ERR_OUTCOME_UNKNOWN", "window_pattern", ref, true},
		{"ERR_OUTCOME_UNKNOWN", "window_pattern", "", false},
		{"ERR_OUTCOME_UNKNOWN", "window_pattern", "untrusted", false},
		{"ERR_OUTCOME_UNKNOWN", "verify", ref, false},
		{"ERR_TIMEOUT", "window_pattern", ref, false},
		{"ERR_CANCELLED", "window_pattern", ref, false},
		{"ERR_BUSY", "window_pattern", ref, false},
	} {
		msg := actionGuidance(ports.WithActivationCheck(ports.GUIError(tc.code), tc.stage, tc.check))
		if strings.Contains(msg, "foreground_check=") != tc.allow || strings.Contains(msg, "untrusted") || !strings.Contains(msg, "停止输入") {
			t.Error(msg)
		}
	}
	for _, stage := range []string{"window_pattern", "verify", "final_request"} {
		msg := actionGuidance(ports.WithActivationStage(ports.GUIError("ERR_OUTCOME_UNKNOWN"), stage))
		if !strings.HasPrefix(msg, stage+" ") || !strings.Contains(msg, "可能已改变") || !strings.Contains(msg, "停止输入") || !strings.Contains(msg, "勿重开") {
			t.Fatal(msg)
		}
	}
	for _, tc := range []struct{ stage, detail string }{
		{"request", "目标未切换到前台"},
		{"final_request", "目标未切换到前台"},
		{"verify", "未确认稳定焦点"},
	} {
		err := ports.WithActivationStage(ports.GUIError("ERR_WINDOW_NOT_FOCUSED"), tc.stage)
		msg := actionGuidance(err)
		if err.Error() != "ERR_WINDOW_NOT_FOCUSED" || !strings.HasPrefix(msg, tc.stage+" ") || !strings.Contains(msg, tc.detail) || !strings.Contains(msg, "停止输入") {
			t.Fatal(msg)
		}
	}
	if msg := actionGuidance(ports.WithActivationStage(ports.GUIError("ERR_WINDOW_NOT_FOCUSED"), "untrusted text")); msg != "" {
		t.Fatal(msg)
	}
}
