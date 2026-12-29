package app

import (
	"context"
	"encoding/json"
	"errors"
	"octact/core/internal/localapi"
	"os"
	"strings"
	"sync/atomic"
	"testing"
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

type wakeHost struct {
	loopbackHost
	pid atomic.Int64
}

func (h *wakeHost) AllowForeground(pid int) { h.pid.Store(int64(pid)) }

func TestWakeDesktop(t *testing.T) {
	for _, headless := range []bool{false, true} {
		h := &wakeHost{}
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
		if calls.Load() != 1 || shown == headless || (headless && (err == nil || !strings.Contains(err.Error(), "无头服务"))) || (!headless && err != nil) {
			t.Fatal(shown, err)
		}
		if err := server.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}
