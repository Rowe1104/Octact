package node

import (
	"context"
	"encoding/json"
	"image"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/internal/localapi"
	"octact/core/internal/mcp"
	"octact/core/ports"
)

type testGUIHost struct {
	fixture
	d ports.Desktop
}

func (testGUIHost) Desktop() string                     { return "windows" }
func (h testGUIHost) GUI(context.Context) ports.Desktop { return h.d }

type testDesktop struct {
	ports.Desktop
	calls int
	reads int
}

func (d *testDesktop) Session(context.Context) (ports.SessionInfo, ports.GUIError) {
	return ports.SessionInfo{Generation: "test", Displays: []ports.Display{{ID: "d0"}}}, ""
}
func (d *testDesktop) Windows(context.Context, string) ([]ports.Window, ports.GUIError) {
	return []ports.Window{{ID: "1", PID: 5, Title: "sample 42", Session: "test"}, {ID: "2", PID: 6, Title: "sample", Foreground: true, Session: "test"}}, ""
}
func (d *testDesktop) Controls(_ context.Context, w ports.Window) ([]ports.Element, ports.GUIError) {
	d.reads++
	v := "中文 + 50%"
	return []ports.Element{{ID: "a", Name: "Red", Enabled: d.reads > 1, Value: &v}, {ID: "b", Name: "Blue"}}, ""
}
func (d *testDesktop) Act(_ context.Context, w ports.Window, a ports.Action) error {
	d.calls++
	if a.Target == nil || a.Target.ID != "a" || w.ID != "2" {
		return ports.GUIError("ERR_INPUT_FAILED")
	}
	return nil
}
func (d *testDesktop) CaptureDisplay(context.Context, ports.SessionInfo, ports.Display) (image.Image, ports.GUIError) {
	return image.NewRGBA(image.Rect(0, 0, 3, 2)), ""
}
func TestGUIObservationAndDispatch(t *testing.T) {
	ctx := t.Context()
	d := new(testDesktop)
	engine := New(testGUIHost{d: d}, t.TempDir(), "test")
	engine.ctx = ctx
	for _, tc := range []struct{ op, args, code string }{
		{"gui_snapshot", `{"window":"sample"}`, "ERR_WINDOW_AMBIGUOUS"},
		{"gui_snapshot", `{"window":"42"}`, "ERR_WINDOW_NOT_FOUND"},
		{"gui_wait", `{"window":"2","pid":6,"enabled":"RED","timeout_ms":2000}`, ""},
		{"gui_wait", `{"window":"2","text":"中文 +"}`, ""},
		{"gui_wait", `{"window_title":"sample","pid":5}`, ""},
		{"gui_wait", `{"window_title":"missing","timeout_ms":5}`, "ERR_TIMEOUT"},
		{"gui_wait", `{"window":"2","enabled":"blue","timeout_ms":5}`, "ERR_TIMEOUT"},
		{"gui_snapshot", `{"window":"1","max_elements":0}`, "ERR_INVALID_PARAMS"},
		{"gui_capture", `{"display":"d0","quality":50}`, "ERR_INVALID_PARAMS"},
		{"gui_capture", `{"display":"d0","max_edge":0}`, "ERR_INVALID_PARAMS"},
		{"gui_capture", `{"display":"d0","quality":0,"format":"jpeg"}`, "ERR_INVALID_PARAMS"},
		{"gui_capture", `{"display":"d1"}`, "ERR_DISPLAY_NOT_FOUND"},
		{"gui_capture", `{"window":"1","display":"d0"}`, "ERR_INVALID_PARAMS"},
		{"gui_capture", `{"display":"d0"}`, ""},
		{"gui_act", `{"action":"activate","window":"sample 42","pid":5}`, "ERR_INVALID_PARAMS"},
		{"gui_act", `{"action":"activate","window":"1","pid":6}`, "ERR_WINDOW_NOT_FOUND"},
		{"gui_act", `{"action":"click","window":"2","pid":5,"ref":"a"}`, "ERR_WINDOW_NOT_FOUND"},
		{"gui_act", `{"action":"click","window":"2","ref":"b"}`, "ERR_ELEMENT_STALE"},
		{"gui_act", `{"action":"click","window":"2","ref":"old"}`, "ERR_ELEMENT_STALE"},
		{"gui_act", `{"action":"click","window":"2","ref":"a"}`, ""},
	} {
		if !isRemoteCallable(tc.op) {
			t.Fatal(tc.op)
		}
		out, err := engine.executeLocal(ctx, tc.op, json.RawMessage(tc.args))
		if err != nil && err.Error() != tc.code || err == nil && tc.code != "" {
			t.Errorf("%s %s: %v", tc.op, tc.args, err)
		}
		if err == nil && tc.op == "gui_act" && out.(result)["verified"] != false {
			t.Error(out)
		}
	}
	if d.calls != 1 {
		t.Fatal(d.calls)
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := engine.handleGUIWait(cancelCtx, []byte(`{"window_title":"sample"}`)); err == nil || err.Error() != "ERR_CANCELLED" {
		t.Error(err)
	}
}

type launchHost struct {
	testGUIHost
	started []ports.ProcessRequest
}

func TestWaitConditionFeedback(t *testing.T) {
	e := New(testGUIHost{d: new(testDesktop)}, t.TempDir(), "test")
	e.ctx = t.Context()
	for _, tc := range []struct{ args, code, reason string }{
		{`{"window_title":"sample","pid":99,"timeout_ms":20}`, "ERR_TIMEOUT", "wait_pid_timeout"},
		{`{"window":"2","text":"missing","pid":6,"timeout_ms":20}`, "ERR_TIMEOUT", "wait_pid_timeout"},
		{`{"window_title":"missing","timeout_ms":20}`, "ERR_TIMEOUT", "wait_timeout"},
		{`{"window_title":"sample"}`, "ERR_WINDOW_AMBIGUOUS", ""},
		{`{"window":"2","text":"sample","pid":99}`, "ERR_WINDOW_NOT_FOUND", ""},
		{`{"window_title":"sample","pid":0}`, "ERR_INVALID_PARAMS", ""},
	} {
		_, err := e.handleGUIWait(t.Context(), []byte(tc.args))
		if err == nil || err.Error() != tc.code || localapi.ErrorResponse(err).GUIReason != tc.reason {
			t.Fatal(tc, err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond*20)
	defer cancel()
	_, err := e.handleGUIWait(ctx, []byte(`{"window_title":"missing","pid":99}`))
	if err == nil || err.Error() != "ERR_TIMEOUT" || localapi.ErrorResponse(err).GUIReason != "" {
		t.Fatal("client deadline misclassified", err)
	}
}

// Force a deadline inside either window enumeration or control observation,
// rather than during the delay between polls.
type waitDeadlineDesktop struct {
	testDesktop
	blockAt      int
	controls     bool
	failure      ports.GUIError
	observations int
}

func (d *waitDeadlineDesktop) observe(ctx context.Context) ports.GUIError {
	d.observations++
	if d.observations != d.blockAt {
		return ""
	}
	if d.failure != "" {
		return d.failure
	}
	<-ctx.Done()
	return "ERR_CANCELLED"
}

func (d *waitDeadlineDesktop) Windows(ctx context.Context, session string) ([]ports.Window, ports.GUIError) {
	if !d.controls {
		if code := d.observe(ctx); code != "" {
			return nil, code
		}
	}
	return d.testDesktop.Windows(ctx, session)
}

func (d *waitDeadlineDesktop) Controls(ctx context.Context, w ports.Window) ([]ports.Element, ports.GUIError) {
	if d.controls {
		if code := d.observe(ctx); code != "" {
			return nil, code
		}
	}
	return d.testDesktop.Controls(ctx, w)
}

func TestGUIWaitDeadlineDuringObservation(t *testing.T) {
	for _, tc := range []struct {
		name, fields   string
		controls       bool
		blockAt        int
		parentDeadline bool
		failure        ports.GUIError
		code, reason   string
	}{
		{"title pid", `"window_title":"missing","pid":6`, false, 2, false, "", "ERR_TIMEOUT", "wait_pid_timeout"},
		{"title", `"window_title":"missing"`, false, 2, false, "", "ERR_TIMEOUT", "wait_timeout"},
		{"text window lookup", `"window":"2","text":"missing","pid":6`, false, 2, false, "", "ERR_TIMEOUT", "wait_pid_timeout"},
		{"enabled window lookup", `"window":"2","enabled":"missing"`, false, 2, false, "", "ERR_TIMEOUT", "wait_timeout"},
		{"enabled control read", `"window":"2","enabled":"missing","pid":6`, true, 2, false, "", "ERR_TIMEOUT", "wait_pid_timeout"},
		{"text control read", `"window":"2","text":"missing"`, true, 2, false, "", "ERR_TIMEOUT", "wait_timeout"},
		{"first read incomplete", `"window_title":"missing","pid":6`, false, 1, false, "", "ERR_TIMEOUT", ""},
		{"first control read incomplete", `"window":"2","text":"missing"`, true, 1, false, "", "ERR_TIMEOUT", ""},
		{"parent deadline", `"window":"2","text":"missing","pid":6`, false, 2, true, "", "ERR_TIMEOUT", ""},
		{"provider failure", `"window":"2","enabled":"missing","pid":6`, true, 2, false, "ERR_UNAVAILABLE", "ERR_UNAVAILABLE", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &waitDeadlineDesktop{blockAt: tc.blockAt, controls: tc.controls, failure: tc.failure}
				e := New(testGUIHost{d: d}, t.TempDir(), "test")
				e.ctx = t.Context()
				ctx := t.Context()
				if tc.parentDeadline {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, 175*time.Millisecond)
					defer cancel()
				}
				_, err := e.handleGUIWait(ctx, []byte(`{"timeout_ms":200,`+tc.fields+`}`))
				if d.observations != tc.blockAt || err == nil || err.Error() != tc.code || localapi.ErrorResponse(err).GUIReason != tc.reason {
					t.Fatalf("observations=%d error=%v expected %s %s", d.observations, err, tc.code, tc.reason)
				}
			})
		})
	}
}

func (h *launchHost) StartProcess(req ports.ProcessRequest) (ports.ManagedProcess, error) {
	h.started = append(h.started, req)
	return h.fixture.StartProcess(req)
}

type lockedDesktop struct{ testDesktop }

func (*lockedDesktop) Session(context.Context) (ports.SessionInfo, ports.GUIError) {
	return ports.SessionInfo{}, "ERR_DESKTOP_LOCKED"
}

func TestVisibleProcessStart(t *testing.T) {
	ctx := t.Context()
	const open = `{"argv":["应用.exe","中文 + 50%"],"visible":true}`
	for _, tc := range []struct {
		host Native
		code string
	}{
		{fixture{}, "ERR_HEADLESS_DISPLAY"},
		{testGUIHost{}, "ERR_UNAVAILABLE"},
		{testGUIHost{d: new(lockedDesktop)}, "ERR_DESKTOP_LOCKED"},
	} {
		e := New(tc.host, t.TempDir(), "test")
		e.ctx = ctx
		if _, err := e.handleProcessStart(ctx, []byte(open)); err == nil || err.Error() != tc.code {
			t.Fatal(err)
		}
	}
	h := &launchHost{testGUIHost: testGUIHost{d: new(testDesktop)}}
	e := New(h, t.TempDir(), "test")
	e.ctx = ctx
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := e.handleProcessStart(cancelled, []byte(open)); err == nil || err.Error() != "ERR_CANCELLED" {
		t.Fatal(err)
	}
	for _, bad := range []string{`{"command":"","argv":["app"],"visible":true}`, `{"Argv":["app"],"visible":true}`, `{"command":"app","visible":true}`, `{"argv":["app"],"visible":null}`, `{"argv":["app"],"Visible":true}`, `{"argv":[""],"visible":true}`} {
		if _, err := e.handleProcessStart(ctx, []byte(bad)); err == nil || err.Error() != "ERR_INVALID_PARAMS" {
			t.Fatal(bad, err)
		}
	}
	if len(h.started) != 0 {
		t.Fatal("unexpected launch")
	}
	for i, raw := range []string{`{"command":"app"}`, open} {
		v, err := e.handleProcessStart(ctx, []byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		res := v.(result)
		if err = e.procs[res["process_id"].(string)].killIfRunning(true); err != nil {
			t.Fatal(err)
		}
		if res["launch_status"] != "process_created" || (res["guidance"] != nil) != (i == 1) || h.started[i].Visible != (i == 1) || (res["visible_requested"] == true) != (i == 1) || res["foreground"] != nil {
			t.Fatal(res)
		}
		if i == 1 && (!strings.Contains(res["guidance"].(string), "未请求前台") || res["foreground_requested"] != nil) {
			t.Fatal(res)
		}
	}
	if h.started[1].Argv[1] != "中文 + 50%" {
		t.Fatal(h.started)
	}
}

func TestForegroundLaunchContract(t *testing.T) {
	h := &launchHost{testGUIHost: testGUIHost{d: new(testDesktop)}}
	e := New(h, t.TempDir(), "test")
	e.ctx = t.Context()
	for _, bad := range []string{
		`{"argv":["app"],"visible":true,"foreground":true}`,
		`{"host":"local","argv":["app"],"foreground":true}`,
		`{"host":"local","command":"app","visible":true,"foreground":true}`,
		`{"host":"local","argv":["app"],"visible":true,"Foreground":true}`,
		`{"host":"local","argv":["app"],"visible":true,"foreground":null}`,
		`{"host":"local","argv":["app"],"visible":true,"foreground":false,"foreground":true}`,
	} {
		if _, err := e.handleProcessStart(e.ctx, []byte(bad)); err == nil || err.Error() != "ERR_INVALID_PARAMS" {
			t.Fatal(bad, err)
		}
	}
	if len(h.started) != 0 {
		t.Fatal("unexpected launch")
	}
	const remote = `{"host":"target","argv":["app"],"visible":true,"foreground":true}`
	wire := peerArgs("process_start", []byte(remote))
	if extractHostField(wire) != "local" || peerArgs("process_start", []byte(`{"host":"a","host":"b","foreground":true}`)) != nil {
		t.Fatal(string(wire))
	}
	got, err := e.handleProcessStart(e.ctx, wire)
	if err != nil {
		t.Fatal(err)
	}
	res := got.(result)
	if err := e.procs[res["process_id"].(string)].killIfRunning(true); err != nil {
		t.Fatal(err)
	}
	if len(h.started) != 1 || !h.started[0].Foreground || res["foreground_requested"] != true || res["visible_requested"] != true || res["foreground"] != nil || res["verified"] != nil || !strings.Contains(res["guidance"].(string), "已请求显示和前台") {
		t.Fatal(res)
	}
}

func TestGUIViewRouting(t *testing.T) {
	d := new(testDesktop)
	e := New(testGUIHost{d: d}, t.TempDir(), "test")
	ctx := t.Context()
	e.ctx = ctx
	view := func(ctx context.Context, since string) result {
		args := result{"window": "2", "query": "red", "max_elements": 2}
		if since != "" {
			args["since"] = since
		}
		raw, _ := json.Marshal(args)
		v, err := e.handleGUISnapshot(ctx, raw)
		if err != nil {
			t.Fatal(err)
		}
		return v.(result)
	}
	if got := view(ctx, ""); got["snapshot_id"] != nil {
		t.Fatal("unscoped cursor", got)
	}
	local := withSnapshotScope(ctx, "local:mcp")
	id := view(local, "")["snapshot_id"].(string)
	if got := view(withSnapshotScope(ctx, "remote:fixture"), id); got["delta"] != false || got["fallback"] != true {
		t.Fatal("scope leak", got)
	}
	if got := view(local, id); got["delta"] != true || got["total"] != 1 {
		t.Fatal(got)
	}
	v, err := e.handleGUICapture(ctx, []byte(`{"display":"d0","max_edge":2,"quality":50,"format":"jpeg"}`))
	if err != nil || v.(result)["mime"] != "image/jpeg" || v.(result)["width"] != 2 {
		t.Fatal(v, err)
	}
}

type observedDragDesktop struct{ testDesktop }

func (d *observedDragDesktop) Act(_ context.Context, _ ports.Window, a ports.Action) error {
	a.Report.PointerPathObserved = true
	return nil
}

func TestDragObservationIsNotEffectVerification(t *testing.T) {
	e := New(testGUIHost{d: new(observedDragDesktop)}, t.TempDir(), "test")
	e.ctx = t.Context()
	v, err := e.handleGUIAct(e.ctx, []byte(`{"window":"2","pid":6,"action":"drag","path":[0.3,0.4,0.6,0.7]}`))
	if err != nil {
		t.Fatal(err)
	}
	r := v.(result)
	if r["pointer_path_observed"] != true || r["verified"] != false || r["verification"] != "unverified" {
		t.Fatal(r)
	}
}

type missedPointerDesktop struct {
	testDesktop
	attempts atomic.Int32
}

func (d *missedPointerDesktop) Act(_ context.Context, _ ports.Window, a ports.Action) error {
	d.attempts.Add(1)
	switch a.Action {
	case "click":
		a.Report.PointerReason = "stationary_timeout"
	case "scroll":
		a.Report.PointerReason = "off_target"
	case "drag":
		a.Report.PointerReason = "button_changed"
		return ports.GUIError("ERR_OUTCOME_UNKNOWN")
	case "middle_click":
		a.Report.PointerReason = "untrusted diagnostic"
	}
	return ports.GUIError("ERR_POINTER_MISMATCH")
}

func TestPointerGuidanceThroughPeerAndLoopback(t *testing.T) {
	d := new(missedPointerDesktop)
	_, target, _ := launchWithHost(t, testGUIHost{d: d})
	_, controller, _ := launch(t)
	code := callJSON(t, target, "connection_code", map[string]any{})["code"]
	callJSON(t, controller, "hosts_add", map[string]any{"alias": "test", "code": code})
	for i, tc := range []struct{ args, code, reason string }{
		{`"action":"click","x":0.1,"y":0.5`, "ERR_POINTER_MISMATCH", "stationary_timeout"},
		{`"action":"scroll","x":0.1,"y":0.5,"delta":-120`, "ERR_POINTER_MISMATCH", "off_target"},
		{`"action":"drag","path":[0.1,0.2,0.3,0.4]`, "ERR_OUTCOME_UNKNOWN", "button_changed"},
		{`"action":"middle_click","x":0.1,"y":0.5`, "ERR_POINTER_MISMATCH", ""},
		{`"action":"right_click","x":0.1,"y":0.5`, "ERR_POINTER_MISMATCH", ""},
	} {
		req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"gui_act","arguments":{"host":"test","window":"2","pid":6,` + tc.args + `}}}`
		raw := mcp.Respond(t.Context(), []byte(req), "test", controller.Call)
		var reply struct {
			Result struct {
				IsError bool
				Content []struct{ Text string }
			}
		}
		if json.Unmarshal(raw, &reply) != nil || !reply.Result.IsError || len(reply.Result.Content) == 0 || reply.Result.Content[0].Text != tc.code {
			t.Fatal(string(raw))
		}
		if tc.reason != "" {
			if len(reply.Result.Content) != 2 || !strings.HasPrefix(reply.Result.Content[1].Text, tc.reason+" ") || !strings.Contains(reply.Result.Content[1].Text, "停止") {
				t.Fatal(string(raw))
			}
		} else if len(reply.Result.Content) != 1 {
			t.Fatal("unknown feedback forwarded")
		}
		if d.attempts.Load() != int32(i+1) {
			t.Fatal("unexpected repeated action")
		}
	}
}

type changingWindowDesktop struct {
	testDesktop
	current ports.Window
	change  func(*ports.Window)
}

func (d *changingWindowDesktop) Windows(context.Context, string) ([]ports.Window, ports.GUIError) {
	return []ports.Window{d.current}, ""
}

func (d *changingWindowDesktop) Controls(_ context.Context, w ports.Window) ([]ports.Element, ports.GUIError) {
	if w != d.current {
		return nil, "ERR_ELEMENT_STALE"
	}
	d.reads++
	if d.reads == 1 {
		d.change(&d.current)
		return nil, ""
	}
	return []ports.Element{{Name: "完成"}}, ""
}

func TestGUIWaitRefreshesPinnedWindow(t *testing.T) {
	for _, tc := range []struct {
		name     string
		change   func(*ports.Window)
		replaced bool
	}{
		{"title", func(w *ports.Window) { w.Title = "已加载" }, false},
		{"resize", func(w *ports.Window) { w.Client.Width++ }, false},
		{"pid", func(w *ports.Window) { w.PID++ }, true},
		{"session", func(w *ports.Window) { w.Session = "next" }, true},
		{"id", func(w *ports.Window) { w.Title = w.ID; w.ID = "other" }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &changingWindowDesktop{current: ports.Window{ID: "app", PID: 5, Session: "test", Title: "加载中"}, change: tc.change}
			e := New(testGUIHost{d: d}, t.TempDir(), "test")
			e.ctx = t.Context()
			out, err := e.handleGUIWait(t.Context(), []byte(`{"window":"加载中","text":"完成","timeout_ms":2000}`))
			if tc.replaced {
				if err != ports.GUIError("ERR_WINDOW_NOT_FOUND") || d.reads != 1 {
					t.Fatal(out, err, d.reads)
				}
				return
			}
			if err != nil || d.reads != 2 {
				t.Fatal(err, d.reads)
			}
			window := out.(result)["window"].(result)
			if window["title"] != d.current.Title || window["client_physical"] != d.current.Client {
				t.Fatal(window)
			}
		})
	}
}
