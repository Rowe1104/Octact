package node

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
)

// All business requests enter under Engine.mu before touching any resource.
// Persistent resources outlive their opening requests. Connections, keepalives,
// status probes and host discovery alone are not business activity.
type activity struct {
	requests   int
	installing bool
	remotePTY  map[[2]string]bool
	blocks     atomic.Int32
	successes  atomic.Uint64
}

func business(action string) bool {
	switch action {
	case "host_status", "hosts_list", "direct", "unknown":
		return false
	case "fs_transfer", "tunnel_open", "tunnel_close", "tunnel_list", "setup_apply", "setup_remove",
		"hosts_add", "hosts_delete", "hosts_update", "settings_update", "reset_token", "audit_export":
		return true
	}
	return isRemoteCallable(action)
}

func (e *Engine) enter() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.activity.installing || e.closing {
		return false
	}
	e.activity.requests++
	return true
}

func (e *Engine) leave() {
	e.mu.Lock()
	e.activity.requests--
	e.mu.Unlock()
}

func (e *Engine) activityLocked() string {
	a := &e.activity
	if e.ctx == nil || e.ctx.Err() != nil || e.closing {
		return "unknown"
	}
	if a.installing || a.requests != 0 || a.blocks.Load() != 0 || len(a.remotePTY)+len(e.tunnels)+len(e.hijacked) > 0 {
		return "busy"
	}
	for _, p := range e.ptys {
		if p.running() {
			return "busy"
		}
	}
	for _, p := range e.procs {
		select {
		case <-p.proc.Done():
		default:
			return "busy"
		}
	}
	return "idle"
}

func (e *Engine) Activity() (string, uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.activityLocked(), e.activity.successes.Load()
}

// ReserveInstall is held from explicit confirmation through handoff. On
// failure the caller releases it; success keeps admission closed until exit.
func (e *Engine) ReserveInstall() (func(), bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.activityLocked() != "idle" {
		return nil, false
	}
	e.activity.installing = true
	return func() { e.mu.Lock(); e.activity.installing = false; e.mu.Unlock() }, true
}

func (e *Engine) remoteTerminal(host, action string, args, reply json.RawMessage) {
	if action != "pty_open" && action != "pty_close" && action != "pty_io" {
		return
	}
	var v struct {
		ID     string `json:"pty_id"`
		Closed bool
	}
	if action == "pty_close" {
		reply = args
	}
	if json.Unmarshal(reply, &v) != nil || v.ID == "" {
		return
	}
	key := [2]string{host, v.ID}
	e.mu.Lock()
	defer e.mu.Unlock()
	if action == "pty_close" || v.Closed {
		delete(e.activity.remotePTY, key)
		return
	}
	if action == "pty_io" {
		return
	}
	if e.activity.remotePTY == nil {
		e.activity.remotePTY = make(map[[2]string]bool)
	}
	e.activity.remotePTY[key] = true
}

// Count completed operations, never probes, block fragments, PTY polling,
// failed commands or a connection to this same instance.
func (e *Engine) succeeded(peer, action string, reply json.RawMessage) {
	if e.showWindow == nil || (!business(action) && action != "tunnel_session") || peer == "" || peer == e.store.Settings().NodeID {
		return
	}
	switch action {
	case "pty_io", "pty_close", "tunnel_close", "tunnel_list", "tunnel_open":
		return
	case "exec":
		var r struct {
			Exit    *int `json:"exit_code"`
			Timeout bool `json:"timed_out"`
		}
		if json.Unmarshal(reply, &r) != nil || r.Exit == nil || *r.Exit != 0 || r.Timeout {
			return
		}
	}
	e.activity.successes.Add(1)
}

func (e *Engine) incomingSuccess(r *http.Request, action string, reply json.RawMessage) {
	if e.showWindow != nil && verifiedCaller(r) {
		e.succeeded(r.Header.Get("X-Octact-Peer"), action, reply)
	}
}
