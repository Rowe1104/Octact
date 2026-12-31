package node

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"testing"
	"time"

	"octact/core/ports"
)

type delayedPTYHost struct {
	fixture
	opening chan struct{}
	release chan struct{}
}

func (h delayedPTYHost) OpenPTY(r ports.PTYRequest) (ports.PTYSession, error) {
	close(h.opening)
	<-h.release
	return h.fixture.OpenPTY(r)
}

func desktopPair(t *testing.T, other Native) (*Engine, *Engine) {
	t.Helper()
	a, _, _ := launch(t)
	b, _, _ := launchWithHost(t, other)
	show := func(context.Context) error { return nil }
	a.AttachWindow(show, nil)
	b.AttachWindow(show, nil)
	if _, err := a.store.AddCode(b.store.Settings().Code(b.Addr()), "peer"); err != nil {
		t.Fatal(err)
	}
	return a, b
}

func dispatchPTY(t *testing.T, e *Engine, action, id string) map[string]any {
	t.Helper()
	args := map[string]string{"host": "peer"}
	if id != "" {
		args["pty_id"] = id
	}
	v, err := e.dispatch(t.Context(), "mcp", action, activityArgs(t, args))
	if err != nil {
		t.Fatal(err)
	}
	var reply map[string]any
	if err = json.Unmarshal(v.(json.RawMessage), &reply); err != nil {
		t.Fatal(err)
	}
	return reply
}
func activityArgs(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestRemoteTerminalOutputEOFKeepsGate(t *testing.T) {
	a, b := desktopPair(t, fixture{})
	id := dispatchPTY(t, a, "pty_open", "")["pty_id"].(string)
	b.mu.Lock()
	p := b.ptys[id]
	b.mu.Unlock()
	f := p.sess.(*fakePTY)
	if err := f.pw.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.notify:
	case <-time.After(3 * time.Second):
		t.Fatal("no EOF")
	}
	r := dispatchPTY(t, a, "pty_io", id)
	if r["closed"] != true || r["running"] != true {
		t.Fatal(r)
	}
	if state, _ := a.Activity(); state != "busy" {
		t.Fatalf("closed=true running=true activity=%s", state)
	}
	if _, ok := a.ReserveInstall(); ok {
		t.Fatal("accepted running terminal")
	}
	dispatchPTY(t, a, "pty_close", id)
	if state, _ := a.Activity(); state != "idle" {
		t.Fatal(state)
	}
}

func TestRemoteTerminalLateOpen(t *testing.T) {
	for _, readd := range []bool{false, true} {
		t.Run(map[bool]string{true: "readded", false: "deleted"}[readd], func(t *testing.T) {
			h := delayedPTYHost{fixture{}, make(chan struct{}), make(chan struct{})}
			a, b := desktopPair(t, h)
			done := make(chan error, 1)
			go func() {
				_, err := a.dispatch(t.Context(), "mcp", "pty_open", json.RawMessage(`{"host":"peer"}`))
				done <- err
			}()
			select {
			case <-h.opening:
			case err := <-done:
				t.Fatal(err)
			case <-time.After(5 * time.Second):
				t.Fatal("no open")
			}
			defer func() {
				select {
				case <-h.release:
				default:
					close(h.release)
				}
			}()
			if _, err := a.dispatch(t.Context(), "cli", "hosts_delete", json.RawMessage(`{"alias":"peer"}`)); err != nil {
				t.Fatal(err)
			}
			if readd {
				if _, err := a.store.AddCode(b.store.Settings().Code(b.Addr()), "peer"); err != nil {
					t.Fatal(err)
				}
			}
			close(h.release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if state, n := a.Activity(); state != "idle" || n != 0 {
				t.Fatalf("stale open activity=%s successes=%d", state, n)
			}
		})
	}
}

func TestSettingsRefreshObservesTerminalExit(t *testing.T) {
	a, b := desktopPair(t, fixture{})
	id := dispatchPTY(t, a, "pty_open", "")["pty_id"].(string)
	b.mu.Lock()
	f := b.ptys[id].sess.(*fakePTY)
	b.mu.Unlock()
	if _, err := f.pw.Write([]byte("retained")); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	for range 8 {
		if _, err := a.dispatch(t.Context(), "ui", "settings", json.RawMessage("{}")); err != nil {
			t.Fatal(err)
		}
	}
	until := time.Now().Add(5 * time.Second)
	for {
		state, _ := a.Activity()
		if state == "idle" {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("no terminal refresh from settings: %s", state)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if out := dispatchPTY(t, a, "pty_io", id)["output"]; out != "retained" {
		t.Fatalf("probe consumed output: %q", out)
	}
}

func TestSettingsTerminalThrottle(t *testing.T) {
	a, b := desktopPair(t, fixture{})
	id := dispatchPTY(t, a, "pty_open", "")["pty_id"].(string)
	now := time.Now()
	a.refreshTerminals(now)
	until := time.Now().Add(6 * time.Second)
	for {
		a.mu.Lock()
		busy := a.activity.probing
		state := a.activity.remotePTY[[2]string{b.store.Settings().NodeID, id}]
		a.mu.Unlock()
		if !busy {
			if state == nil || !state.known || state.probed.IsZero() {
				t.Fatal("missing first probe")
			}
			for range 50 {
				a.refreshTerminals(now.Add(time.Second))
			}
			a.mu.Lock()
			repeated := a.activity.probing || a.activity.remotePTY[[2]string{b.store.Settings().NodeID, id}] != state
			a.mu.Unlock()
			if repeated {
				t.Fatal("repeated probe before cooldown")
			}
			break
		}
		if time.Now().After(until) {
			t.Fatal("probe timeout")
		}
		time.Sleep(time.Millisecond)
	}
	dispatchPTY(t, a, "pty_close", id)
}

func TestTunnelCompletion(t *testing.T) {
	for _, mode := range []string{"half-close", "reset-client", "reset-target"} {
		t.Run(mode, func(t *testing.T) {
			a, b := desktopPair(t, fixture{})
			target, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer target.Close()
			target.(*net.TCPListener).SetDeadline(time.Now().Add(8 * time.Second))
			v, err := a.dispatch(t.Context(), "mcp", "tunnel_open", activityArgs(t, map[string]any{"host": "peer", "remote_addr": target.Addr().String()}))
			if err != nil {
				t.Fatal(err)
			}
			r := v.(result)
			client, err := net.DialTimeout("tcp4", r["local_addr"].(string), 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			server, err := target.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			for _, c := range []net.Conn{server, client} {
				c.SetDeadline(time.Now().Add(6 * time.Second))
			}
			transfer := func(from, to net.Conn) {
				t.Helper()
				if _, err := from.Write([]byte("data")); err != nil {
					t.Fatal(err)
				}
				var buf [4]byte
				if _, err := io.ReadFull(to, buf[:]); err != nil || string(buf[:]) != "data" {
					t.Fatal(err)
				}
			}
			transfer(client, server)
			transfer(server, client)
			var want uint64
			if mode == "half-close" {
				if err := client.(*net.TCPConn).CloseWrite(); err != nil {
					t.Fatal(err)
				}
				if _, err = io.ReadAll(server); err != nil {
					t.Fatal(err)
				}
				transfer(server, client)
				if err := server.(*net.TCPConn).CloseWrite(); err != nil {
					t.Fatal(err)
				}
				if _, err = io.ReadAll(client); err != nil {
					t.Fatal(err)
				}
				want = 1
			} else {
				src, dst := client, server
				if mode == "reset-target" {
					src, dst = server, client
				}
				if err := src.(*net.TCPConn).SetLinger(0); err != nil {
					t.Fatal(err)
				}
				src.Close()
				io.ReadAll(dst)
				dst.Close()
			}
			if _, err = a.dispatch(t.Context(), "mcp", "tunnel_close", activityArgs(t, map[string]any{"tunnel_id": r["tunnel_id"]})); err != nil {
				t.Fatal(err)
			}
			for name, e := range map[string]*Engine{"outbound": a, "inbound": b} {
				deadline := time.Now().Add(5 * time.Second)
				for {
					state, count := e.Activity()
					if state == "idle" {
						if count != want {
							t.Errorf("%s counted=%d want=%d", name, count, want)
						}
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("still busy", name)
					}
					time.Sleep(time.Millisecond)
				}
			}
		})
	}
}
