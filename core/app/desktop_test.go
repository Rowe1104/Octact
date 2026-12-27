package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	p "octact/core/internal/protocol"
)

type testSurface struct {
	commands []string
	Surface
	replies []string
}

func (s *testSurface) Deliver(value string) { s.replies = append(s.replies, value) }

func (s *testSurface) Window(action string) { s.commands = append(s.commands, action) }
func TestWindowCommandsAreBounded(t *testing.T) {
	s := new(testSurface)
	d := document{nonce: "test"}
	for _, msg := range []string{
		`W{"v":1,"nonce":"wrong","id":"1","action":"maximize"}`,
		`W{"v":1,"nonce":"test","id":"1","action":"maximize","target":"other"}`,
		`W{"v":1,"nonce":"test","id":"1","action":"maximize"}`,
		`W{"v":1,"nonce":"test","id":"1","action":"close"}`,
		`W{"v":1,"nonce":"test","id":"2","action":"execute"}`,
		`W{"v":1,"nonce":"test","id":"3","action":"restore"}`,
	} {
		d.receive(t.Context(), s, msg)
	}
	if strings.Join(s.commands, ",") != "maximize,restore" || d.last != 0 || len(s.replies) != 0 {
		t.Fatal("window command escaped its channel")
	}
}

func TestDocumentRejectsUntrustedMessages(t *testing.T) {
	s := new(testSurface)
	d := document{nonce: "test", busy: make(chan struct{}, 1)}
	ctx := t.Context()
	for _, line := range []string{
		"", "A{}", "A" + strings.Repeat(" ", 65537),
		`A{"v":1,"nonce":"other","id":"1","op":"listNodes","args":{}}`,
		`A{"v":2,"nonce":"test","id":"1","op":"listNodes","args":{}}`,
		`A{"v":1,"nonce":"test","id":"1","id":"2","op":"listNodes","args":{}}`,
		`A{"v":1,"nonce":"test","id":"1","op":"listNodes","args":{},"other":1}`,
		`A{"v":1,"nonce":"test","id":"01","op":"listNodes","args":{}}`,
	} {
		d.receive(ctx, s, line)
	}
	if len(s.replies) != 0 || d.last != 0 {
		t.Fatal("invalid envelope reached dispatch")
	}
	for i, line := range []string{
		`A{"v":1,"nonce":"test","id":"1","op":"pause","args":{}}`,
		`S{"v":1,"nonce":"test","id":"2","op":"listNodes","args":{}}`,
		`A{"v":1,"nonce":"test","id":"3","op":"exec.run","args":{}}`,
		`A{"v":1,"nonce":"test","id":"4","op":"requestPair","args":{"uri":"secret"}}`,
		`A{"v":1,"nonce":"test","id":"5","op":"requestUpdate","args":{"url":"secret"}}`,
	} {
		d.receive(ctx, s, line)
		d.receive(ctx, s, line)
		if len(s.replies) != i+1 || !strings.Contains(s.replies[i], "ERR_INVALID_PARAMS") || strings.Contains(s.replies[i], "secret") {
			t.Fatal("invalid op or replay")
		}
	}
	d.busy <- struct{}{}
	d.receive(ctx, s, `A{"v":1,"nonce":"test","id":"6","op":"listNodes","args":{}}`)
	if !strings.Contains(s.replies[5], "ERR_BUSY") {
		t.Fatal("missing backpressure")
	}
	closed, cancel := context.WithCancel(ctx)
	cancel()
	d.receive(closed, s, `A{"v":1,"nonce":"test","id":"7","op":"listNodes","args":{}}`)
	if d.last != 6 {
		t.Fatal("closed document")
	}
}

func TestDesktopArguments(t *testing.T) {
	for _, tt := range []struct {
		op, raw string
		ok      bool
	}{
		{"readStatus", `{"target":"remote"}`, true},
		{"readStatus", `{"target":"local"}`, false},
		{"runDoctor", `{"target":"remote","endpoint":"10.0.0.1:80"}`, false},
		{"requestRoute", `{"target":"remote","enabled":true}`, true},
		{"requestRoute", `{"target":"remote","enabled":"true"}`, false},
		{"requestGrant", `{"id":"xyz","generation":1,"scopes":["readonly"]}`, true},
		{"requestGrant", `{"id":"xyz","generation":1,"scopes":["readonly","gui.input"]}`, false},
		{"requestGrant", `{"id":"xyz","generation":1,"scopes":["readonly","readonly"]}`, false},
		{"requestRevoke", `{"id":"xyz","generation":0}`, false},
		{"readAudit", `{"from":"2026-01-01T00:00:00.000Z","to":"2026-01-02T00:00:00.000Z","export":true}`, true},
		{"readAudit", `{"from":"2026-01-01T00:00:00.000Z","to":"2026-01-02T00:00:00.000Z","export":true,"cursor":"x"}`, false},
		{"readAudit", `{"from":"2026-01-01T00:00:00.000Z","to":"2026-01-02T00:00:00.000Z","export":"/tmp/a"}`, false},
	} {
		a, e := p.ParseStrictJSON([]byte(tt.raw), 65536)
		if e != nil || validDesktop(tt.op, a) != tt.ok {
			t.Error(tt.op, tt.raw)
		}
	}
	if validDesktop("requestGrant", p.Object{"id": "xyz", "generation": json.Number("9007199254740992"), "scopes": []any{"readonly"}}) {
		t.Error("rounded generation")
	}
}

func TestDesktopResources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "中文 English # & 🐙.html")
	b := []byte("test")
	hash := fmt.Sprintf("%x", sha256.Sum256(b))
	if _, e := VerifiedResource(path, hash); e == nil {
		t.Fatal("missing")
	}
	if e := os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := VerifiedResource(path, hash); e != nil {
		t.Fatal(e)
	}
	if _, e := VerifiedResource(path, ""); e == nil {
		t.Fatal("tampered")
	}
}

func TestTemporaryPairBoundary(t *testing.T) {
	if !validDesktop("requestPair", p.Object{}) || !validDesktop("requestPair", p.Object{"temporary": true}) {
		t.Fatal("expected manual and temporary native entry points")
	}
	for _, args := range []p.Object{{"temporary": false}, {"temporary": "true"}, {"temporary": true, "uri": "secret"}, {"mode": "cross"}} {
		if validDesktop("requestPair", args) {
			t.Fatal("the renderer cannot supply a ticket or select its transport")
		}
	}
	if validDesktop("prepareCross", p.Object{}) {
		t.Fatal("selecting a tab must not start the overlay")
	}
}
