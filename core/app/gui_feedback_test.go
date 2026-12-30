package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/node"
	"octact/core/ports"
)

// Both APIs, both nodes and peer TLS are real. Only the process and desktop
// are fixtures. No system input, browser, relay or user home is involved.
type browserHost struct {
	loopbackHost
	started, written, entered atomic.Bool
	incomplete                atomic.Bool
	types                     atomic.Int32
}

type browserProcess struct{}

func (browserProcess) PID() int              { return 810 }
func (browserProcess) Running() bool         { return false }
func (browserProcess) ExitCode() (int, bool) { return 0, true }
func (browserProcess) Output() []byte        { return nil }
func (browserProcess) Kill(bool) error       { return nil }
func (browserProcess) Done() <-chan struct{} { ch := make(chan struct{}); close(ch); return ch }

const browserURL = "https://github.com/Rowe1104/Octact"

func (*browserHost) Desktop() string { return "windows" }
func (*browserHost) Capture(context.Context, ports.Window) (image.Image, ports.GUIError) {
	return nil, "ERR_UNAVAILABLE"
}
func (*browserHost) Secure(dir string) error { return os.MkdirAll(dir, 0700) }
func (*browserHost) Lock(path string) (io.Closer, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
}
func (*browserHost) Target() (string, string)                                { return "windows", "amd64" }
func (*browserHost) Overview(string) (uint64, uint64, uint64, uint64, error) { return 1, 1, 1, 1, nil }
func (h *browserHost) GUI(context.Context) ports.Desktop                     { return h }
func (*browserHost) Session(context.Context) (ports.SessionInfo, ports.GUIError) {
	return ports.SessionInfo{Generation: "test"}, ""
}
func (h *browserHost) StartProcess(r ports.ProcessRequest) (ports.ManagedProcess, error) {
	if !r.Visible || !r.Foreground || len(r.Argv) != 2 || r.Argv[0] != `C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe` || r.Argv[1] != browserURL || !h.started.CompareAndSwap(false, true) {
		return nil, ports.GUIError("ERR_INVALID_PARAMS")
	}
	return browserProcess{}, nil
}
func (h *browserHost) Windows(context.Context, string) ([]ports.Window, ports.GUIError) {
	title := "旧标签 + 50% 🧭"
	if h.started.Load() {
		title = "New tab — Edge"
	}
	if h.entered.Load() {
		title = "Rowe1104/Octact — Edge"
	}
	return []ports.Window{{Session: "test", ID: "42", PID: 720, Title: title, Foreground: true}}, ""
}
func (h *browserHost) Controls(context.Context, ports.Window) ([]ports.Element, ports.GUIError) {
	value := "about:blank"
	if h.written.Load() {
		value = browserURL
	}
	return []ports.Element{
		{ID: "win", Role: "window", Focused: true},
		{ID: "doc", Role: "document", Focused: true},
		{ID: "uia-address", Name: "地址和搜索栏", Enabled: true, Role: "input", Focused: true, Actions: []string{"set_value"}, Value: &value},
	}, ""
}
func (h *browserHost) InputControls(ctx context.Context, w ports.Window) ([]ports.Element, ports.GUIError) {
	if h.incomplete.Load() {
		return nil, "ERR_ELEMENT_STALE"
	}
	return h.Controls(ctx, w)
}

func (h *browserHost) Act(_ context.Context, w ports.Window, a ports.Action) error {
	if w.ID != "42" || w.PID != 720 {
		return ports.GUIError("ERR_WINDOW_NOT_FOUND")
	}
	switch a.Action {
	case "type_text":
		h.types.Add(1)
		if a.Target == nil {
			a.Report.InputReason = "focus_ambiguous"
			return ports.GUIError("ERR_ELEMENT_STALE")
		}
		if a.Text == "partial" {
			a.Report.InputReason = "input_unknown"
			return ports.GUIError("ERR_OUTCOME_UNKNOWN")
		}
		if a.Ref == "uia-address" && a.Target.ID == a.Ref && a.Text == "中文 + 50% 🧭" {
			a.Report.Method = "send_input"
			return nil
		}
	case "set_value":
		if a.Target != nil && a.Target.ID == "uia-address" && a.Text == browserURL {
			h.written.Store(true)
			a.Report.Method = "uia.set_value"
			a.Report.Verification = "verified"
			return nil
		}
	case "press_key":
		if a.Key == "Enter" && h.written.Load() {
			h.entered.Store(true)
			return nil
		}
	}
	return ports.GUIError("ERR_INVALID_PARAMS")
}

func browserNode(t *testing.T, h *browserHost) (string, localapi.Runtime) {
	t.Helper()
	dir := t.TempDir()
	s, err := config.Open(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Update(func(c *config.Settings) { c.ListenAddr = "127.0.0.1:0"; c.EasyTierEnabled = false }); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	e := node.New(h, dir, "test")
	if err = e.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := e.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	rt, err := localapi.Client(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir, rt
}

// Keep stdin open while waiting for replies. EOF signals a disconnect and
// can cancel a slow tool call before its response is written.
func browserStdio(t *testing.T, h *browserHost) func(string, any) json.RawMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	in, requests := io.Pipe()
	responses, out := io.Pipe()
	done := make(chan int, 1)
	var diag bytes.Buffer
	go func() {
		defer out.Close()
		defer in.Close()
		done <- Execute(ctx, h, []string{"mcp"}, in, out, &diag)
	}()
	t.Cleanup(func() {
		defer cancel()
		requests.Close()
		responses.Close()
		if rc := <-done; rc != 0 || diag.Len() != 0 {
			t.Errorf("MCP exit %d: %s", rc, diag.String())
		}
	})
	reader := bufio.NewReader(responses)
	id := 0
	rpc := func(method string, params any) json.RawMessage {
		t.Helper()
		id++
		if err := json.NewEncoder(requests).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		line, err := reader.ReadBytes('\n')
		var reply struct {
			ID     int
			Result json.RawMessage
		}
		if err != nil || json.Unmarshal(line, &reply) != nil || reply.ID != id || reply.Result == nil {
			t.Fatalf("invalid %s reply: %v", method, err)
		}
		return reply.Result
	}
	rpc("initialize", json.RawMessage(`{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"bare","version":"1"}}`))
	if _, err := io.WriteString(requests, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	return rpc
}

func TestBrowserFeedbackThroughCLIAndStdio(t *testing.T) {
	for _, mode := range []string{"v2", "mcp"} {
		t.Run(mode, func(t *testing.T) {
			target, h := new(browserHost), new(browserHost)
			_, peer := browserNode(t, target)
			dir, controller := browserNode(t, h)
			t.Setenv("OCTACT_HOME", dir)
			raw, err := peer.Call(t.Context(), "cli", "connection_code", nil)
			var c struct{ Code string }
			if err != nil || json.Unmarshal(raw, &c) != nil || c.Code == "" {
				t.Fatal("missing fixture connection")
			}
			add, _ := json.Marshal(map[string]string{"alias": "lab", "code": c.Code})
			if _, err = controller.Call(t.Context(), "cli", "hosts_add", add); err != nil {
				t.Fatal(err)
			}
			var rpc func(string, any) json.RawMessage
			if mode == "mcp" {
				rpc = browserStdio(t, h)
			}
			call := func(name, params, code string, want ...string) string {
				t.Helper()
				params = `{"host":"lab"` + params + `}`
				var got string
				if mode == "mcp" {
					response := rpc("tools/call", map[string]any{"name": name, "arguments": json.RawMessage(params)})
					var reply struct {
						IsError bool
						Content []struct{ Text string }
					}
					if json.Unmarshal(response, &reply) != nil || reply.IsError != (code != "") || len(reply.Content) == 0 {
						t.Fatalf("%s invalid MCP result", name)
					}
					items := reply.Content
					got = items[0].Text
					if code != "" {
						if got != code || len(items) != 2 {
							t.Fatal(name, got)
						}
						got += "\n" + items[1].Text
					}
				} else {
					var out, diag bytes.Buffer
					rc := Execute(t.Context(), h, []string{"v2", name, "-"}, io.NopCloser(strings.NewReader(params)), &out, &diag)
					got = strings.TrimSpace(out.String())
					if code != "" {
						if rc != 50 || out.Len() != 0 || !strings.HasPrefix(diag.String(), code+"\n") {
							t.Fatal(name, rc, diag.String())
						}
						got = strings.TrimSpace(diag.String())
					} else if rc != 0 || diag.Len() != 0 {
						t.Fatal(name, rc, diag.String())
					}
				}
				for _, part := range want {
					if !strings.Contains(got, part) {
						t.Fatalf("%s missing %q in %s", name, part, got)
					}
				}
				if strings.Contains(got, "\ufffd") || code != "" && strings.Contains(got, "PRIVATE") {
					t.Fatal("lossy or unsafe response")
				}
				t.Log(name, got)
				return got
			}
			call("gui_windows", "", "", "旧标签 + 50% 🧭", `"pid":720`)
			call("process_start", `,"argv":["C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe","`+browserURL+`"],"visible":true,"foreground":true`, "", `"pid":810`, "process_created", "visible_requested", "foreground_requested", "未验证")
			call("gui_wait", `,"pid":810,"window_title":"Edge","timeout_ms":30`, "ERR_TIMEOUT", "wait_pid_timeout", "gui_windows", "跨 PID")
			call("gui_windows", "", "", "New tab", `"pid":720`)
			call("gui_snapshot", `,"window":"42"`, "", "地址和搜索栏", "uia-address", "set_value")
			const pin = `,"window":"42","pid":720`
			const typing = pin + `,"action":"type_text"`
			call("gui_act", typing+`,"text":"PRIVATE"`, "ERR_ELEMENT_STALE", "focus_ambiguous not_sent", "多个元素报告聚焦", "未发送按键", "gui_snapshot", "set_value")
			target.incomplete.Store(true)
			call("gui_snapshot", `,"window":"42"`, "", "uia-address")
			call("gui_act", typing+`,"ref":"PRIVATE-old","text":"PRIVATE"`, "ERR_ELEMENT_STALE", "input_check_failed not_sent", "未发送按键")
			call("gui_act", typing+`,"ref":"uia-address","text":"PRIVATE"`, "ERR_ELEMENT_STALE", "input_check_failed not_sent", "未发送按键")
			if target.types.Load() != 1 {
				t.Fatal("incomplete input binding reached provider")
			}
			target.incomplete.Store(false)
			call("gui_act", typing+`,"ref":"PRIVATE-old","text":"PRIVATE"`, "ERR_ELEMENT_STALE", "ref_stale not_sent")
			if target.types.Load() != 1 {
				t.Fatal("stale ref reached provider or action replayed")
			}
			call("gui_act", typing+`,"ref":"uia-address","text":"中文 + 50% 🧭"`, "", "send_input")
			if got := call("gui_act", typing+`,"ref":"uia-address","text":"partial"`, "ERR_OUTCOME_UNKNOWN", "input_unknown unknown", "勿盲目重试"); strings.Contains(got, "未发送") {
				t.Fatal(got)
			}
			call("gui_act", pin+`,"action":"set_value","ref":"uia-address","text":"`+browserURL+`"`, "", `"verified":true`, "uia.set_value")
			call("gui_snapshot", `,"window":"42"`, "", browserURL, "New tab", `"focused":true`)
			call("gui_act", pin+`,"action":"press_key","keys":["Enter"]`, "", `"ok":true`)
			call("gui_snapshot", `,"window":"42"`, "", browserURL, "Rowe1104/Octact — Edge")
			if target.types.Load() != 3 || h.started.Load() {
				t.Fatal("unexpected dispatch")
			}
			for _, rt := range []localapi.Runtime{controller, peer} {
				data, err := rt.Call(t.Context(), "cli", "audit_query", json.RawMessage(`{"action":"gui_act"}`))
				if err != nil || !bytes.Contains(data, []byte("ERR_ELEMENT_STALE")) {
					t.Fatal("missing code in audit")
				}
				for _, secret := range []string{"PRIVATE", "uia-address", "focus_ambiguous", "input_check_failed", "未发送按键", browserURL, "中文 +"} {
					if bytes.Contains(data, []byte(secret)) {
						t.Fatal("unexpected detail in audit")
					}
				}
			}
		})
	}
}
