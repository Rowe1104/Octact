package node

import (
	"context"
	"encoding/json"
	"image"
	"testing"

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
		if h.started[i].Visible != (i == 1) || (res["visible_requested"] == true) != (i == 1) || res["foreground"] != nil {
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
	if len(h.started) != 1 || !h.started[0].Foreground || res["foreground_requested"] != true || res["visible_requested"] != true || res["foreground"] != nil || res["verified"] != nil {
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
