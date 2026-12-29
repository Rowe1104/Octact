package node

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"octact/core/internal/mcp"
	"octact/core/ports"
)

type activationDesktop struct {
	testDesktop
	launched, active atomic.Bool
	actions, inputs  atomic.Int32
}

func (d *activationDesktop) Windows(context.Context, string) ([]ports.Window, ports.GUIError) {
	if !d.launched.Load() {
		return nil, ""
	}
	return []ports.Window{
		{ID: "42", PID: 4242, Session: "test", Title: "Canvas", Foreground: d.active.Load()},
		{ID: "43", PID: 5, Session: "test", Title: "Canvas"},
	}, ""
}
func (d *activationDesktop) Act(_ context.Context, w ports.Window, a ports.Action) error {
	if a.Action != "activate" {
		d.inputs.Add(1)
		return ports.GUIError("ERR_INPUT_FAILED")
	}
	d.actions.Add(1)
	if w.ID == "43" {
		a.Report.ActivationStage = "request"
		return ports.GUIError("ERR_FOREGROUND_DENIED")
	}
	d.active.Store(true)
	w.Foreground = true
	w.Scale = 1.5
	a.Report.Activated = &w
	a.Report.Verification = "verified"
	a.Report.Delivery = "foreground"
	return nil
}

type activationHost struct {
	testGUIHost
	starts atomic.Int32
}

func (h *activationHost) StartProcess(req ports.ProcessRequest) (ports.ManagedProcess, error) {
	h.starts.Add(1)
	h.d.(*activationDesktop).launched.Store(true)
	return h.fixture.StartProcess(req)
}

func TestActivationViaMCPPeer(t *testing.T) {
	d := new(activationDesktop)
	h := &activationHost{testGUIHost: testGUIHost{d: d}}
	_, target, _ := launchWithHost(t, h)
	_, controller, _ := launch(t)
	code := callJSON(t, target, "connection_code", map[string]any{})["code"]
	callJSON(t, controller, "hosts_add", map[string]any{"alias": "lab", "code": code})
	call := func(name, args, want string) string {
		t.Helper()
		req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":{"host":"lab"` + args + `}}}`
		raw := mcp.Respond(t.Context(), []byte(req), "test", controller.Call)
		var reply struct {
			Result struct {
				IsError bool
				Content []struct{ Text string }
			}
		}
		if json.Unmarshal(raw, &reply) != nil || reply.Result.IsError != (want != "") || len(reply.Result.Content) == 0 {
			t.Fatal(string(raw))
		}
		items := reply.Result.Content
		if want != "" && items[0].Text != want {
			t.Fatal(string(raw))
		}
		if want == "ERR_FOREGROUND_DENIED" && (len(items) != 2 || !strings.HasPrefix(items[1].Text, "request ") || !strings.Contains(items[1].Text, "停止输入")) {
			t.Fatal(string(raw))
		}
		return items[0].Text
	}
	if strings.Contains(call("gui_windows", "", ""), "Canvas") {
		t.Fatal("premature window")
	}
	started := call("process_start", `,"argv":["fixture"],"visible":true,"foreground":true`, "")
	if !strings.Contains(started, `"foreground_requested":true`) || !strings.Contains(started, `"pid":4242`) {
		t.Fatal(started)
	}
	call("gui_wait", `,"window_title":"Canvas"`, "ERR_WINDOW_AMBIGUOUS")
	window := call("gui_wait", `,"window_title":"Canvas","pid":4242`, "")
	if !strings.Contains(window, `"id":"42"`) || d.actions.Load() != 0 {
		t.Fatal(window)
	}
	call("gui_act", `,"action":"activate","window":"44","pid":4242`, "ERR_WINDOW_NOT_FOUND")
	call("gui_act", `,"action":"activate","window":"42","pid":5`, "ERR_WINDOW_NOT_FOUND")
	result := call("gui_act", `,"action":"activate","window":"42","pid":4242`, "")
	for _, field := range []string{`"verified":true`, `"focus_within":true`, `"foreground":true`, `"scale":1.5`} {
		if !strings.Contains(result, field) {
			t.Fatal(result)
		}
	}
	call("gui_wait", `,"window":"42","pid":4242,"text":"Red"`, "")
	call("gui_act", `,"action":"activate","window":"43","pid":5`, "ERR_FOREGROUND_DENIED")
	if h.starts.Load() != 1 || d.actions.Load() != 2 || d.inputs.Load() != 0 {
		t.Fatal("unexpected dispatch")
	}
}
