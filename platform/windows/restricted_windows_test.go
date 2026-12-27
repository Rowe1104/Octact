package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"octact/core/app"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type restrictedWindow struct {
	t     *testing.T
	host  *bench
	saved bool
	reply chan string
}

func (*restrictedWindow) OutboundOnly() bool { return true }
func (s *restrictedWindow) Prompt(_ context.Context, kind, body string) (string, bool) {
	return "", kind == "confirm" && body != ""
}
func (s *restrictedWindow) Deliver(response string) { s.reply <- response }
func (s *restrictedWindow) Run(ctx context.Context, token []byte, post func(string)) error {
	t := s.t
	sequence := 0
	call := func(op string, args obj) obj {
		sequence++
		post("A" + encode(obj{"v": 1, "nonce": string(token), "id": fmt.Sprint(sequence), "op": op, "args": args}))
		select {
		case msg := <-s.reply:
			var r obj
			if json.Unmarshal([]byte(msg), &r) != nil || r["id"] != fmt.Sprint(sequence) {
				t.Fatal("invalid envelope")
			}
			return r
		case <-time.After(5 * time.Second):
			t.Fatal("missing response")
		}
		return nil
	}
	state := call("readIdentity", obj{})["result"].(obj)
	if state["restricted"] != true || state["indicator"] != false || state["enabled"] != false || state["configured"] != s.saved || state["paused"] != s.saved {
		t.Fatal(state)
	}
	for _, op := range []string{"requestServe", "requestInvite", "requestResume", "requestPolicy"} {
		args := obj{}
		if op == "requestServe" {
			args["enabled"] = true
		}
		if op == "requestPolicy" {
			args["action"] = "apply"
		}
		if call(op, args)["error"].(obj)["message"] != "ERR_UNAVAILABLE" {
			t.Fatal("allowed", op)
		}
	}
	s.host.want(t, "ERR_UNAVAILABLE", "serve", "--listen", "127.0.0.1:37681")
	s.host.want(t, "ERR_UNAVAILABLE", "resume")
	if s.host.ok(t, "inspect")["indicator_ready"] != false {
		t.Fatal("unexpected registration")
	}
	return nil
}

func TestRestrictedWorkbenchRealIPC(t *testing.T) {
	root := fixtureRoot(t)
	initial := app.DesktopHash
	defer func() { app.DesktopHash = initial }()
	marker := []byte("OCTACT_DOCUMENT_TOKEN")
	app.DesktopHash = fmt.Sprintf("%x", sha256.Sum256(marker))
	if err := os.WriteFile(filepath.Join(root, "workbench.html"), marker, 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "受限 # local")
	for _, saved := range []bool{false, true} {
		h := &bench{dir: dir, ready: make(chan struct{})}
		if saved {
			path := filepath.Join(dir, "policy.yaml")
			raw, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			text := strings.Replace(string(raw), "enabled: false", "enabled: true", 1)
			if e = os.WriteFile(path, []byte(text), 0600); e != nil {
				t.Fatal(e)
			}
		}
		s := &restrictedWindow{t, h, saved, make(chan string, 1)}
		if e := app.Desktop(h, s, dir, root); e != nil {
			t.Fatal(e)
		}
	}
}
