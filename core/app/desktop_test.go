package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/localapi"
	"octact/core/internal/update"
)

type testFrame struct{ commands []string }

func (*testFrame) Run(context.Context, []byte, func(string)) error { return nil }
func (*testFrame) Deliver(string)                                  {}
func (s *testFrame) Window(text string)                            { s.commands = append(s.commands, text) }

func TestClipboardRequiresBoundMessage(t *testing.T) {
	d := document{nonce: "test"}
	d.client.Token = "secret"
	s := new(testFrame)
	send := func(id, nonce, auth, text string) {
		m := map[string]any{"v": 1, "id": id, "nonce": nonce, "authorization": auth, "url": "window:clipboard", "args": map[string]any{"text": text}}
		b, _ := json.Marshal(m)
		d.receive(t.Context(), s, "A"+string(b))
	}
	send("1", "other", "Bearer secret", "x")
	send("1", "test", "other", "x")
	send("1", "test", "Bearer secret", strings.Repeat("a", 49153))
	send("2", "test", "Bearer secret", "中文 ☑")
	send("2", "test", "Bearer secret", "replay")
	if len(s.commands) != 1 || !strings.Contains(s.commands[0], "中文 ☑") {
		t.Fatal("unexpected clipboard command")
	}
}

func (*testFrame) ForceQuit()          {}
func (*testFrame) TraySupported() bool { return true }
func (*testFrame) SetInbound(int, int) {}

func TestWindowLocaleRequiresValidFrame(t *testing.T) {
	d := document{nonce: "test"}
	s := new(testFrame)
	for _, line := range []string{
		`W{"v":1,"nonce":"wrong","id":"1","action":"locale:zh-CN"}`,
		`W{"v":1,"nonce":"test","id":"1","action":"locale:en-US"}`,
		`W{"v":1,"nonce":"test","id":"1","action":"locale:zh-CN"}`,
		`W{"v":1,"nonce":"test","id":"2","action":"locale:en"}`,
		`W{"v":1,"nonce":"test","id":"3","action":"locale:zh-CN","extra":0}`,
		`W{"v":1,"nonce":"test","id":"4","action":"locale:zh-CN"}`,
	} {
		d.receive(t.Context(), s, line)
	}
	if strings.Join(s.commands, ",") != "locale:en-US,locale:zh-CN" {
		t.Fatal(s.commands)
	}
}

type wakeHost struct {
	loopbackHost
	locale string
	pid    atomic.Int64
}

func (h *wakeHost) SystemLocale() string { return h.locale }

func (h *wakeHost) AllowForeground(pid int) { h.pid.Store(int64(pid)) }

func TestWakeDesktop(t *testing.T) {
	for _, tc := range []struct{ locale, wantErr string }{
		{"", ""},
		{"zh-CN", "当前实例正以无头服务模式运行，请先停止服务再启动工作台。ERR_HEADLESS_DISPLAY"},
		{"en-US", "ERR_HEADLESS_DISPLAY · Stop the headless service for this instance before starting the workbench"},
	} {
		headless := tc.wantErr != ""
		h := &wakeHost{locale: tc.locale}
		dir := t.TempDir()
		if shown, err := wakeDesktop(t.Context(), h, dir, false); shown || err != nil {
			t.Fatal(shown, err)
		}
		var calls atomic.Int32
		server, err := localapi.Start(t.Context(), h, dir, "test", func(_ context.Context, source, action string, _ json.RawMessage) (any, error) {
			if action == "hosts_list" && source == "mcp" {
				return []any{}, nil
			}
			if source != "ui" || action != "window_show" || h.pid.Load() != int64(os.Getpid()) {
				t.Error("bad show request", source, action)
			}
			calls.Add(1)
			if headless {
				return nil, errors.New("ERR_HEADLESS_DISPLAY")
			}
			return map[string]bool{"ok": true}, nil
		}, func() {})
		if err != nil {
			t.Fatal(err)
		}
		shown, err := wakeDesktop(t.Context(), h, dir, true)
		if calls.Load() != 1 || shown == headless || (headless && (err == nil || err.Error() != tc.wantErr)) || (!headless && err != nil) {
			t.Fatal(shown, err)
		}
		if err := server.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

type bridgeUpdateHost struct {
	loopbackHost
	update.Native
	opened chan string
}

func (*bridgeUpdateHost) Target() (string, string) { return "linux", "amd64" }
func (*bridgeUpdateHost) ReadSecretLine(context.Context, string) ([]byte, error) {
	panic("unexpected prompt")
}
func (h *bridgeUpdateHost) OpenUpdateTarget(target string) error { h.opened <- target; return nil }

type updateFrame struct {
	testFrame
	messages chan string
}

func (s *updateFrame) Deliver(value string) { s.messages <- value }

func TestDesktopNamedStatus(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	h := &wakeHost{}
	var calls atomic.Int32
	server, err := localapi.Start(ctx, h, dir, "test", func(_ context.Context, source, action string, raw json.RawMessage) (any, error) {
		calls.Add(1)
		if source != "ui" || action != "host_status" || string(raw) != `{"host":"实验室"}` {
			t.Error("unexpected probe", source, action)
		}
		return map[string]any{"connection": "quic", "latency_ms": 0, "network_scope": "lan", "transport_protocol": "quic"}, nil
	}, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close(ctx)
	rt, err := localapi.Client(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	d := document{nonce: "test", busy: make(chan struct{}, 1), client: rt}
	s := &updateFrame{messages: make(chan string, 1)}
	raw, _ := json.Marshal(map[string]any{"v": 1, "id": "1", "nonce": d.nonce, "authorization": "Bearer " + rt.Token, "url": "http://" + rt.Addr + "/v2/host_status", "args": map[string]string{"host": "实验室"}})
	d.receive(ctx, s, "A"+string(raw))
	select {
	case msg := <-s.messages:
		var reply struct{ Result map[string]any }
		if err := json.Unmarshal([]byte(msg), &reply); err != nil {
			t.Fatal(err)
		}
		r := reply.Result
		if calls.Load() != 1 || r["connection"] != "quic" || r["latency_ms"] != float64(0) || r["network_scope"] != "lan" || r["transport_protocol"] != "quic" {
			t.Fatal("unexpected desktop status")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing status reply")
	}
}

func TestDesktopUpdateBoundary(t *testing.T) {
	ctx := t.Context()
	h := &bridgeUpdateHost{opened: make(chan string, 2)}
	s := &updateFrame{messages: make(chan string, 16)}
	d := document{nonce: "test", dir: t.TempDir(), host: h, busy: make(chan struct{}, 16)}
	d.client.Token = "secret"
	d.attachUpdates(ctx, s)
	defer d.updates.Close(ctx)
	send := func(id int, action, nonce, auth string, args map[string]any) {
		raw, _ := json.Marshal(map[string]any{"v": 1, "id": fmt.Sprint(id), "nonce": nonce, "authorization": auth, "url": "window:" + action, "args": args})
		d.receive(ctx, s, "A"+string(raw))
	}
	empty := map[string]any{}
	send(1, "open-release", "bad", "Bearer secret", empty)
	send(1, "open-release", "test", "Bearer bad", empty)
	send(1, "update-status", "test", "Bearer secret", empty)
	send(1, "open-release", "test", "Bearer secret", empty)
	reply := func(id int, success bool) {
		t.Helper()
		select {
		case data := <-s.messages:
			var msg struct {
				ID, Nonce string
				Result    update.Status
				Error     *struct{ Code string }
			}
			if err := json.Unmarshal([]byte(data), &msg); err != nil || msg.ID != fmt.Sprint(id) || msg.Nonce != "test" || success != (msg.Error == nil) || success && msg.Result.State != "idle" {
				t.Fatal("unexpected reply", data)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no update reply")
		}
	}
	reply(1, true)
	for i, op := range []string{"update-status", "update-check", "update-download", "update-cancel", "update-install", "update-open-dir", "open-release", "check-update", "open-release?url=bad"} {
		id := i + 2
		send(id, op, "test", "Bearer secret", map[string]any{"url": "https://github.com/Rowe1104/Octact/releases/../../evil", "directory": ".."})
		reply(id, false)
	}
	send(12, "update-open-dir", "test", "Bearer secret", empty)
	reply(12, false)
	send(13, "update-install", "test", "Bearer secret", empty)
	reply(13, false)
	if len(h.opened) != 0 {
		t.Fatal("renderer-controlled target opened")
	}
	send(14, "open-release", "test", "Bearer secret", empty)
	reply(14, true)
	const base = "https://github.com/Rowe1104/Octact/releases"
	if len(h.opened) != 1 || <-h.opened != base {
		t.Fatal("release fallback")
	}
	for _, tag := range []string{"v1.2.3?url=other", "v1.2.3#fragment", "v1.2.3/../x", "https://evil.example/"} {
		if update.ReleasePage(tag) != base {
			t.Fatal("untrusted release tag", tag)
		}
	}
}

type congestedFrame struct {
	testFrame
	full       bool
	rejections []string
}

func (s *congestedFrame) AdmitRequest() bool { return !s.full }
func (s *congestedFrame) Deliver(raw string) { s.rejections = append(s.rejections, raw) }

func TestDesktopBusyBeforeDispatch(t *testing.T) {
	d := document{nonce: "test"}
	d.client.Token = "token"
	s := &congestedFrame{full: true}
	send := func(id int, nonce string) {
		d.receive(t.Context(), s, fmt.Sprintf(`A{"v":1,"id":"%d","authorization":"Bearer token","nonce":"%s","url":"window:clipboard","args":{"text":"fixture"}}`, id, nonce))
	}
	send(1, "wrong")
	send(1, "test")
	if len(s.commands) != 0 || len(s.rejections) != 1 {
		t.Fatalf("commands=%d rejections=%d", len(s.commands), len(s.rejections))
	}
	var msg struct {
		ID, Nonce string
		Error     struct{ Code string }
	}
	if err := json.Unmarshal([]byte(s.rejections[0]), &msg); err != nil || msg.ID != "1" || msg.Nonce != "test" || msg.Error.Code != "ERR_BUSY" {
		t.Fatalf("bad rejection %+v err=%v", msg, err)
	}
	s.full = false
	send(1, "test") // replay is not a new request
	send(2, "test")
	if len(s.commands) != 1 || len(s.rejections) != 1 {
		t.Fatal("expected exactly one new command after recovery")
	}
}

func TestDesktopCallTimeoutReturnsErrTimeout(t *testing.T) {
	ctx := t.Context()
	h := &wakeHost{}
	dir := t.TempDir()
	server, err := localapi.Start(ctx, h, dir, "test", func(reqCtx context.Context, _, _ string, _ json.RawMessage) (any, error) {
		<-reqCtx.Done()
		return nil, reqCtx.Err()
	}, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close(ctx) }()
	client, err := localapi.Client(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	s := &updateFrame{messages: make(chan string, 4)}
	d := document{nonce: "test", dir: dir, client: client, busy: make(chan struct{}, 4), timeout: 80 * time.Millisecond}
	raw, _ := json.Marshal(map[string]any{
		"v":             1,
		"id":            "1",
		"nonce":         "test",
		"authorization": "Bearer " + client.Token,
		"url":           "http://" + client.Addr + "/v2/settings",
		"args":          map[string]any{},
	})
	d.receive(ctx, s, "A"+string(raw))
	select {
	case data := <-s.messages:
		var msg struct {
			ID    string
			Error *struct{ Code string }
		}
		if err := json.Unmarshal([]byte(data), &msg); err != nil || msg.ID != "1" || msg.Error == nil || msg.Error.Code != "ERR_TIMEOUT" {
			t.Fatalf("expected ERR_TIMEOUT, got %s", data)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for desktop bridge timeout reply")
	}
}
