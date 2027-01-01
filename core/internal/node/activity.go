package node

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"octact/core/internal/config"
	"sync/atomic"
)

// All business requests enter under Engine.mu before touching any resource.
// Persistent resources outlive their opening requests. Connections, keepalives,
// status probes and host discovery alone are not business activity.
type activity struct {
	requests   int
	probing    bool
	nextProbe  time.Time
	installing bool
	remotePTY  map[[2]string]*terminalState
	blocks     atomic.Int32
	successes  atomic.Uint64
}

func business(action string) bool {
	if NativeOnly && strings.HasPrefix(action, "invite_") {
		return action != "invite_status"
	}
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
	if a.installing || a.requests != 0 || a.blocks.Load() != 0 || len(e.tunnels)+len(e.hijacked) > 0 {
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
	for _, state := range a.remotePTY {
		if state.known {
			return "busy"
		}
	}
	if len(a.remotePTY) > 0 {
		return "unknown"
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

type terminalState struct {
	known        bool
	registration uint64
	probed       time.Time
}

// Responses belong to the registration that initiated the RPC, not to a
// replacement host using the same identity. Return false for stale replies.
func (e *Engine) remoteTerminal(h config.Host, action string, args, reply json.RawMessage, err error) bool {
	if action != "pty_open" && action != "pty_close" && action != "pty_io" {
		return true
	}
	var v struct {
		ID      string `json:"pty_id"`
		Running *bool
	}
	if err != nil || action == "pty_close" {
		reply = args
	}
	if json.Unmarshal(reply, &v) != nil || v.ID == "" {
		return false
	}
	key := [2]string{h.NodeID, v.ID}
	e.mu.Lock()
	defer e.mu.Unlock()
	current, ok := e.store.Find(h.NodeID)
	if !ok || current.NodeID != h.NodeID || current.Registration != h.Registration {
		return false
	}
	sessions := e.activity.remotePTY
	if err != nil {
		if err.Error() == "ERR_NOT_FOUND" {
			delete(sessions, key)
		} else if sessions[key] != nil {
			sessions[key] = &terminalState{registration: h.Registration}
		}
		return false
	}
	// Read EOF closes the output stream only. A command may still be running.
	if action == "pty_close" || v.Running != nil && !*v.Running {
		delete(sessions, key)
		return true
	}
	if action == "pty_io" && (sessions[key] == nil || sessions[key].registration != h.Registration) {
		return true
	}
	if sessions == nil {
		e.activity.remotePTY = make(map[[2]string]*terminalState)
	}
	e.activity.remotePTY[key] = &terminalState{known: action == "pty_open" || v.Running != nil, registration: h.Registration}
	return true
}

// Reuse the visible desktop settings refresh. Probe at most one pending
// peer per interval, never read PTY output, never overlap background probes.
func (e *Engine) refreshTerminals(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	a := &e.activity
	if a.probing || e.closing || a.installing || e.ctx == nil || e.ctx.Err() != nil || now.Before(a.nextProbe) {
		return
	}
	var host string
	var oldest time.Time
	for id, s := range a.remotePTY {
		if now.Sub(s.probed) >= 10*time.Second && (host == "" || s.probed.Before(oldest)) {
			host, oldest = id[0], s.probed
		}
	}
	if host == "" {
		return
	}
	a.probing = true
	a.nextProbe = now.Add(10 * time.Second)
	go func() {
		defer func() { e.mu.Lock(); a.probing = false; e.mu.Unlock() }()
		if h, ok := e.store.Find(host); ok && h.NodeID == host {
			_, _, _ = e.remoteStatus(e.ctx, h)
		}
	}()
}

// Piggyback a bounded liveness query on existing authenticated status probes.
// PTY I/O would drain buffered output. No dedicated polling loop.
const terminalHeader = "X-Octact-PTY-Status"

func validTerminalID(id string) bool {
	n, ok := strings.CutPrefix(id, "pty_")
	if !ok {
		return false
	}
	// Accept both legacy counters and the random base32 suffix generated
	// by pty_open. Never interpret the suffix when looking up a terminal.
	if len(n) == 26 {
		return strings.Trim(n, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == ""
	}
	if len(n) > 20 {
		return false
	}
	_, err := strconv.ParseUint(n, 10, 64)
	return err == nil
}

func (e *Engine) terminalStatus(ids string) string {
	if ids == "" || len(ids) > 64*(len("pty_")+26+1)-1 {
		return ""
	}
	list := strings.Split(ids, ",")
	if len(list) > 64 {
		return ""
	}
	var bits strings.Builder
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, id := range list {
		if !validTerminalID(id) {
			return ""
		}
		if p := e.ptys[id]; p != nil && p.running() {
			bits.WriteByte('1')
		} else {
			bits.WriteByte('0')
		}
	}
	return bits.String()
}

func (e *Engine) terminalProbe(host string, header http.Header) func(string) {
	if e.showWindow == nil {
		return nil
	}
	e.mu.Lock()
	var ids []string
	var states []*terminalState
	for key, state := range e.activity.remotePTY {
		if key[0] == host && validTerminalID(key[1]) {
			state.probed = time.Now()
			ids = append(ids, key[1])
			states = append(states, state)
			if len(ids) == 64 {
				break
			}
		}
	}
	e.mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	header.Set(terminalHeader, strings.Join(ids, ","))
	return func(bits string) {
		known := len(bits) == len(ids) && strings.Trim(bits, "01") == ""
		e.mu.Lock()
		defer e.mu.Unlock()
		for i, id := range ids {
			key := [2]string{host, id}
			if e.activity.remotePTY[key] != states[i] {
				continue
			}
			if known && bits[i] == '0' {
				delete(e.activity.remotePTY, key)
			} else {
				e.activity.remotePTY[key] = &terminalState{known: known, registration: states[i].registration, probed: states[i].probed}
			}
		}
	}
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
