package app

import (
	"context"
	"encoding/json"
	"strings"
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
