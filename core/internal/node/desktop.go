package node

import (
	"context"
	"encoding/json"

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

func (e *Engine) Fresh() bool { return e.store.Fresh() }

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
