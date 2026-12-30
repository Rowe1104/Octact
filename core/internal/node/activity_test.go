package node

import (
	"context"
	"encoding/json"
	"octact/core/ports"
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
