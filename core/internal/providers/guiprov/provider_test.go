package guiprov

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	p "octact/core/internal/protocol"
	"octact/core/ports"
)

type mock struct {
	state              ports.SessionInfo
	ws                 []ports.Window
	nodes              []ports.Element
	problem, enum, act ports.GUIError
	count              int
}

func (m *mock) Session(context.Context) (ports.SessionInfo, ports.GUIError) {
	return m.state, m.problem
}
func (m *mock) Windows(context.Context, string) ([]ports.Window, ports.GUIError) { return m.ws, m.enum }
func (m *mock) Controls(context.Context, ports.Window) ([]ports.Element, ports.GUIError) {
	return m.nodes, ""
}
func (*mock) Capture(context.Context, ports.Window) (image.Image, ports.GUIError) {
	return nil, "ERR_UNAVAILABLE"
}
func (*mock) OCR(context.Context, ports.Window, *ports.Bounds) ([]ports.Word, ports.GUIError) {
	return nil, "ERR_UNAVAILABLE"
}
func (m *mock) Act(_ context.Context, _ ports.Window, a ports.Action, _ int, admit func() error) error {
	if m.act != "" {
		return m.act
	}
	if e := admit(); e != nil {
		return e
	}
	m.count++
	return nil
}
func TestGUIProvider(t *testing.T) {
	now := time.Now()
	win := ports.Window{Session: "g", ID: "1", Title: "Cafe\u0301"}
	m := &mock{state: ports.SessionInfo{Generation: "g", Primary: "Ctrl", Displays: []ports.Display{{}}}, ws: []ports.Window{win}, nodes: []ports.Element{{ID: "item", Role: "button", Name: "执行", Enabled: true}}}
	g := Provider{Desktop: m, Now: func() time.Time { return now }}
	owner := "alice"
	run := func(name string, obj p.Object, want error) p.Object {
		t.Helper()
		// The first validation compiles the embedded schema, especially
		// expensive under -race. Only the negative waits test a deadline.
		budget := 10 * time.Second
		if name == "wait" && want == context.DeadlineExceeded {
			budget = 150 * time.Millisecond
		}
		ctx, cancel := context.WithTimeout(t.Context(), budget)
		defer cancel()
		r, e := g.Run(ctx, Call{Method: "gui." + name, Payload: obj, Owner: owner, Admit: func() error { return nil }})
		if !errors.Is(e, want) {
			t.Fatalf("%s %v want %v", name, e, want)
		}
		if e != nil {
			t.Log(name, e)
		}
		return r
	}
	issue := func() string { return run("windows", p.Object{}, nil)["items"].([]p.Object)[0]["window"].(string) }
	w := issue()
	snapshot := func() string {
		return run("snapshot", p.Object{"window": w}, nil)["items"].([]p.Object)[0]["ref"].(string)
	}
	a := p.Object{"window": w, "ref": snapshot(), "action": "click"}
	run("act", a, nil)
	owner = "bob"
	run("act", a, missing)
	owner = "alice"
	snapshot()
	run("act", a, stale)
	a["ref"] = snapshot()
	m.nodes[0].Name = "changed"
	run("act", a, stale)
	a["ref"] = snapshot()
	for _, e := range []ports.GUIError{"ERR_UIPI_BLOCKED", "ERR_BUSY", "ERR_ELEMENT_STALE", "ERR_DESKTOP_LOCKED"} {
		a["ref"] = snapshot()
		m.act = e
		run("act", a, p.Code(e))
	}
	m.act = ""
	w = issue()
	a["window"] = w
	a["ref"] = snapshot()
	run("act", p.Object{"window": w, "action": "hotkey", "key": "a", "modifiers": []any{"Primary", "Ctrl"}}, p.ErrParams)
	if m.count != 1 {
		t.Fatal("unexpected input fallback")
	}
	now = now.Add(30 * time.Second)
	run("act", a, missing)
	w = issue()
	m.problem = "ERR_DESKTOP_LOCKED"
	run("snapshot", p.Object{"window": w}, p.Code(m.problem))
	m.problem = ""
	run("snapshot", p.Object{"window": w}, missing)
	for len(m.nodes) < 121 {
		m.nodes = append(m.nodes, ports.Element{Name: "xyz"})
	}
	w = issue()
	if r := run("snapshot", p.Object{"window": w}, nil); len(r["items"].([]p.Object)) != 120 || r["truncated"] != true {
		t.Fatal(r)
	}
	run("wait", p.Object{"query": "Café", "condition": "appeared"}, nil)
	for i := range 2 {
		win.ID = "2"
		if i == 0 {
			m.ws = append(m.ws, win)
		} else {
			m.ws = m.ws[1:]
		}
		run("wait", p.Object{"query": "Café", "condition": "gone"}, context.DeadlineExceeded)
	}
	run("wait", p.Object{"window": w, "query": "xyz", "condition": "text"}, missing)
	m.enum = "ERR_UNAVAILABLE"
	run("wait", p.Object{"query": "missing", "condition": "gone"}, p.Code(m.enum))
	m.enum = ""
	m.ws = nil
	run("wait", p.Object{"query": "Café", "condition": "gone"}, nil)
}
func TestGUICaptureLimit(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
	if _, e := Encode(t.Context(), im, 1280, 78); e != p.Code("ERR_CAPTURE_INVALID") {
		t.Fatal(e)
	} else {
		t.Log("black", e)
	}
	rng := rand.New(rand.NewPCG(29, 31))
	for n := range im.Pix {
		im.Pix[n] = byte(rng.Uint32())
		if n%4 == 3 {
			im.Pix[n] = 255
		}
	}
	if _, e := Encode(t.Context(), im, 1280, 78); e != p.ErrLimit {
		t.Fatal(e)
	} else {
		t.Log("large JPEG quality 78", e)
	}
}

type managed struct {
	seat    ports.Seat
	visible ports.GUIError
	b       ports.ProcessBinding
	confirm bool
}

func (m *managed) Inspect(context.Context) (ports.Seat, ports.GUIError) { return m.seat, "" }
func (m *managed) ApprovedImage(context.Context, []string, string) (string, ports.GUIError) {
	return "pin", ""
}
func (m *managed) Confirm(context.Context, ports.Seat, string, []string, string) bool {
	return m.confirm
}
func (m *managed) StartManaged(context.Context, ports.Seat, string, []string, string, string) (ports.ManagedGUI, ports.GUIError) {
	return m, ""
}
func (m *managed) Binding() ports.ProcessBinding { return m.b }
func (m *managed) VisibleOwner(context.Context) (ports.ProcessBinding, ports.GUIError) {
	return m.b, m.visible
}
func (m *managed) TerminateAndVerify(context.Context) bool { return false }
func TestGUIInteractive(t *testing.T) {
	local, peer := strings.Repeat("A", 43), strings.Repeat("B", 42)+"A"
	hello := func(id string) []byte {
		b, _ := json.Marshal(p.Object{"protocol_version": "1.1", "capabilities": []string{p.InteractiveLaunch}, "methods": []string{"process.launch"}, "os": "windows", "arch": "amd64", "node_id": id})
		return b
	}
	raw := []byte(`{"jsonrpc":"2.0","id":"launch","method":"process.launch","params":{"timeout_ms":150,"request_id":"0194b1e8-8f2a-7d3c-9c12-4a2b3c4d5e6f","payload":{"interactive":true,"argv":["C:/Approved/App.exe"]}}}`)
	if _, e := p.Decode(p.Request, raw); e != p.ErrParams {
		t.Fatal(e)
	} else {
		t.Log("v1.0 interactive", e)
	}
	if _, e := p.NegotiateInteractive(hello(local), hello(peer), local, local); e == nil {
		t.Fatal("identity")
	}
	if _, e := p.NegotiateInteractive(hello(local), []byte(strings.Replace(string(hello(peer)), "1.1", "1.0", 1)), local, peer); e != p.ErrVersion {
		t.Fatal(e)
	}
	mode, e := p.NegotiateInteractive(hello(local), hello(peer), local, peer)
	if e != nil {
		t.Fatal(e)
	}
	m := &managed{seat: ports.Seat{Active: true, Account: "user", Generation: "epoch", Isolated: true}, confirm: true, b: ports.ProcessBinding{PID: 123, ID: "h", Generation: "epoch", Account: "user", Image: "pin"}}
	policy := InteractivePolicy{true, true, true}
	l := Launch{Protocol: mode, Host: m, Peer: peer, Check: func(context.Context) (InteractivePolicy, error) { return policy, nil }, Claim: func(context.Context, string, []byte) error { return nil }}
	test := func(want error) LaunchResult {
		t.Helper()
		out, e := l.Run(t.Context(), raw)
		if e != want {
			t.Fatalf("got %v want %v", e, want)
		}
		t.Log("v1.1 mock host", e, "residual", out.Residual)
		return out
	}
	test(nil)
	policy.Inspect = false
	test(p.Code("ERR_SCOPE_DENIED"))
	policy.Inspect = true
	m.seat.Admin = true
	test(sessionLost)
	m.seat.Admin = false
	m.seat.Locked = true
	test(p.Code("ERR_DESKTOP_LOCKED"))
	m.seat.Locked = false
	m.confirm = false
	test(p.Code("ERR_OS_PERMISSION_REQUIRED"))
	m.confirm = true
	m.visible = "ERR_WINDOW_NOT_FOUND"
	if !test(missing).Residual {
		t.Fatal("unreported residual")
	}
}
