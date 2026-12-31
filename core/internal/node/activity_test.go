package node

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"octact/core/ports"
	"strings"
	"sync"
	"testing"
	"time"
)

type blockedCommand struct {
	fixture
	started, finish chan struct{}
}

func (h blockedCommand) Exec(ctx context.Context, req ports.ExecRequest) (ports.ExecResult, error) {
	if req.Command == "等待 & 🧭" {
		close(h.started)
		select {
		case <-h.finish:
		case <-ctx.Done():
			return ports.ExecResult{}, ctx.Err()
		}
	}
	return h.fixture.Exec(ctx, req)
}

func TestDesktopBusinessActivity(t *testing.T) {
	a, rt, _ := launch(t)
	h := blockedCommand{fixture{}, make(chan struct{}), make(chan struct{})}
	b, _, _ := launchWithHost(t, h)
	// These fixtures have no window except for counting completed business.
	show := func(context.Context) error { return nil }
	a.AttachWindow(show, nil)
	b.AttachWindow(show, nil)
	callJSON(t, rt, "hosts_add", map[string]any{"alias": "实验室", "code": b.store.Settings().Code(b.Addr())})
	callJSON(t, rt, "host_status", map[string]any{"host": "实验室"})
	callJSON(t, rt, "exec", map[string]any{"host": "实验室", "command": "fail"})
	expect := func(want string, n uint64) {
		t.Helper()
		for _, e := range []*Engine{a, b} {
			deadline := time.Now().Add(3 * time.Second)
			for {
				actual, count := e.Activity()
				if actual == want && count == n {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("activity %s count %d, want %s %d", actual, count, want, n)
				}
				time.Sleep(time.Millisecond)
			}
		}
	}
	expect("idle", 0)
	done := make(chan error, 1)
	go func() {
		_, err := rt.Call(t.Context(), "mcp", "exec", json.RawMessage(`{"host":"实验室","command":"等待 & 🧭"}`))
		done <- err
	}()
	select {
	case <-h.started:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(10 * time.Second):
		t.Fatal("missing command")
	}
	expect("busy", 0)
	for _, e := range []*Engine{a, b} {
		if _, ok := e.ReserveInstall(); ok {
			t.Fatal("interrupted command")
		}
	}
	close(h.finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	expect("idle", 1)
	id := callJSON(t, rt, "pty_open", map[string]any{"host": "实验室", "command": "测试"})["pty_id"]
	expect("busy", 2)
	callJSON(t, rt, "pty_close", map[string]any{"host": "实验室", "pty_id": id})
	expect("idle", 2)
	release, ok := b.ReserveInstall()
	if !ok {
		t.Fatal("idle persistent connection blocked handoff")
	}
	if _, err := rt.Call(t.Context(), "mcp", "exec", json.RawMessage(`{"host":"实验室","command":"blocked"}`)); err == nil {
		t.Fatal("peer admission")
	}
	release()
	expect("idle", 2)
}

func TestRemoteTerminalExitAndDisconnect(t *testing.T) {
	a, rt, _ := launch(t)
	a.AttachWindow(func(context.Context) error { return nil }, nil)
	b, _, _ := launch(t)
	peer := b.store.Settings()
	callJSON(t, rt, "hosts_add", map[string]any{"alias": "terminal", "code": peer.Code(b.Addr())})
	id := callJSON(t, rt, "pty_open", map[string]any{"host": "terminal", "command": "终端"})["pty_id"].(string)
	check := func(want string) {
		t.Helper()
		if got, _ := a.Activity(); got != want {
			t.Fatalf("activity %s want %s", got, want)
		}
	}
	check("busy")
	header := make(http.Header)
	a.terminalProbe(peer.NodeID, header)("")
	if header.Get(terminalHeader) != id {
		t.Fatal("missing probe")
	}
	check("unknown")
	if _, ok := a.ReserveInstall(); ok {
		t.Fatal("disconnect is not proof of exit")
	}
	callJSON(t, rt, "host_status", map[string]any{"host": "terminal"})
	check("busy")
	b.mu.Lock()
	sess := b.ptys[id].sess
	b.mu.Unlock()
	if err := sess.Close(); err != nil {
		t.Fatal(err)
	}
	callJSON(t, rt, "host_status", map[string]any{"host": "terminal"})
	check("idle")
	// A late status response cannot release a new terminal with a reused ID.
	host, _ := a.store.Find(peer.NodeID)
	msg, _ := json.Marshal(map[string]string{"pty_id": id})
	a.remoteTerminal(host, "pty_open", nil, msg, nil)
	a.remoteTerminal(host, "pty_io", msg, json.RawMessage(`{"pty_id":"`+id+`","closed":true}`), nil)
	check("unknown")
	if _, ok := a.ReserveInstall(); ok {
		t.Fatal("missing running state")
	}
	a.remoteTerminal(host, "pty_open", nil, msg, nil)
	late := a.terminalProbe(peer.NodeID, header)
	a.remoteTerminal(host, "pty_open", nil, msg, nil)
	late("0")
	check("busy")
	a.remoteTerminal(host, "pty_io", msg, nil, errors.New("ERR_NOT_FOUND"))
	check("idle")
	a.remoteTerminal(host, "pty_open", nil, msg, nil)
	stopped, _ := json.Marshal(map[string]any{"pty_id": id, "running": false, "closed": false})
	a.remoteTerminal(host, "pty_io", msg, stopped, nil)
	check("idle")
	if b.terminalStatus("pty_1,other") != "" {
		t.Fatal("accepted invalid id")
	}
}

func TestInstallGate(t *testing.T) {
	e := New(fixture{}, t.TempDir(), "test")
	if _, ok := e.ReserveInstall(); ok {
		t.Fatal("unknown node")
	}
	e.ctx = t.Context()
	for _, op := range []string{"exec", "gui_act", "gui_wait", "fs_transfer", "pty_io", "tunnel_open"} {
		if !business(op) {
			t.Fatal(op)
		}
	}
	for _, op := range []string{"host_status", "hosts_list", "direct"} {
		if business(op) {
			t.Fatal(op)
		}
	}
	e.tunnels["active"] = &activeTunnel{}
	if _, ok := e.ReserveInstall(); ok {
		t.Fatal("tunnel")
	}
	delete(e.tunnels, "active")
	e.activity.blocks.Add(1)
	if _, ok := e.ReserveInstall(); ok {
		t.Fatal("blocks")
	}
	e.activity.blocks.Add(-1)
	p := &fakeManagedProc{done: make(chan struct{})}
	e.procs["test"] = newManagedProc("test", "test", "", p)
	if _, ok := e.ReserveInstall(); ok {
		t.Fatal("long command")
	}
	p.Kill(false)
	for range 100 {
		var group sync.WaitGroup
		var admitted, reserved bool
		var release func()
		group.Go(func() { admitted = e.enter() })
		group.Go(func() { release, reserved = e.ReserveInstall() })
		group.Wait()
		if admitted == reserved {
			t.Fatal("admission and install must be exclusive")
		}
		if admitted {
			e.leave()
		} else {
			release()
		}
	}
}

func TestTerminalProbeIDsAcrossUpdates(t *testing.T) {
	e := new(Engine)
	ids := []string{"pty_1", "pty_18446744073709551615"}
	for len(ids) < 64 {
		ids = append(ids, "pty_"+rand.Text())
	}
	if got := e.terminalStatus(strings.Join(ids, ",")); got != strings.Repeat("0", 64) {
		t.Fatal("mixed identifiers", got)
	}
	for i := range ids {
		ids[i] = "pty_" + rand.Text()
	}
	if got := e.terminalStatus(strings.Join(ids, ",")); got != strings.Repeat("0", 64) {
		t.Fatal("full random batch", got)
	}
	for _, id := range []string{"pty_", "pty_-1", "pty_18446744073709551616", "pty_" + strings.Repeat("0", 26), "pty_" + strings.Repeat("A", 25) + "!", "proc_" + rand.Text(), strings.Join(append(ids, "pty_2"), ",")} {
		if e.terminalStatus(id) != "" {
			t.Fatal("accepted malformed or oversized probe")
		}
	}
}
