package node

import (
	"context"
	"encoding/json"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

func (e *Engine) desktopAction(source, action string, data json.RawMessage) (any, error) {
	if source != "ui" {
		return nil, protocol.ErrParams
	}
	if action == "mesh_credentials" {
		if err := decodeStrict(data, &struct{}{}); err != nil {
			return nil, err
		}
		c := e.store.Settings()
		return result{"mesh_name": c.MeshName, "mesh_secret": c.MeshSecret}, nil
	}
	var a struct {
		ID    string `json:"node_id"`
		Alias string `json:"alias"`
		Code  string `json:"code"`
	}
	if err := decodeStrict(data, &a); err != nil {
		return nil, err
	}
	if err := e.store.UpdateHost(a.ID, a.Alias, a.Code); err != nil {
		return nil, config.ErrInvalid
	}
	if a.Code != "" {
		e.evictPeer(a.ID)
	}
	return result{"ok": true}, nil
}

func (e *Engine) Theme() string { return e.store.Settings().Theme }

func (e *Engine) ActiveSessions() int {
	e.inbound.mu.Lock()
	defer e.inbound.mu.Unlock()
	return len(e.inbound.conns)
}

// AttachWindow is called before Start publishes the loopback endpoint.
func (e *Engine) AttachWindow(show func(context.Context) error, supported func() bool) {
	e.showWindow, e.traySupported = show, supported
}

func (e *Engine) CloseToTray() bool { return e.store.Settings().CloseBehavior == "tray" }

func (e *Engine) windowShow(ctx context.Context, source string, data json.RawMessage) (any, error) {
	if source != "ui" || decodeStrict(data, &struct{}{}) != nil {
		return nil, protocol.ErrParams
	}
	if e.showWindow == nil {
		return nil, protocol.Code("ERR_HEADLESS_DISPLAY")
	}
	if err := e.showWindow(ctx); err != nil {
		return nil, err
	}
	return result{"ok": true}, nil
}

// ReserveUpdate closes admission and checks the confirmed connections
// atomically against the same request lock used by peer and local handlers.
func (e *Engine) ReserveUpdate(approved map[string]bool) (idle, consentChanged bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closing || e.updating || e.requests != 0 || len(e.tunnels) != 0 || len(e.hijacked) != 0 {
		return false, false
	}
	if !e.blocks.mu.TryLock() {
		return false, false
	}
	active := len(e.blocks.slots) != 0
	e.blocks.mu.Unlock()
	if active {
		return false, false
	}
	for _, p := range e.procs {
		if p.running() {
			return false, false
		}
	}
	for _, t := range e.ptys {
		if t.running() {
			return false, false
		}
	}
	if !e.inbound.mu.TryLock() {
		return false, false
	}
	defer e.inbound.mu.Unlock()
	for _, peer := range e.inbound.peers {
		if !peer.expired(time.Now()) && !approved[peer.PeerID+"@"+peer.ConnectedAt.Format(time.RFC3339Nano)] {
			return false, true
		}
	}
	e.updating = true
	return true, false
}

func (e *Engine) ResumeAfterUpdateFailure() {
	e.mu.Lock()
	e.updating = false
	e.mu.Unlock()
}
func (e *Engine) admitRequest() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.updating {
		return false
	}
	e.requests++
	return true
}
func (e *Engine) finishRequest() { e.mu.Lock(); e.requests--; e.mu.Unlock() }
