package node

import (
	"bytes"
	"context"
	"encoding/json"
	"octact/core/internal/localapi"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/config"
)

func TestDesktopActionsAndAudit(t *testing.T) {
	e, rt, _ := launch(t)
	ctx := t.Context()
	call := func(source, action string, args map[string]any, ok bool) json.RawMessage {
		t.Helper()
		if args == nil {
			args = map[string]any{}
		}
		data, _ := json.Marshal(args)
		result, err := rt.Call(ctx, source, action, data)
		if (err == nil) != ok {
			t.Fatalf("%s %s: %v", source, action, err)
		}
		return result
	}
	for range 3 {
		call("ui", "settings", nil, true)
	}
	call("ui", "audit_query", nil, true)
	call("ui", "settings", map[string]any{"invalid": 1}, false)
	call("cli", "settings", nil, true)
	call("mcp", "audit_query", nil, true)
	call("ui", "settings_update", map[string]any{"theme": "system", "listen_addr": "127.0.0.1:8800"}, true)
	if e.settingsPayload()["restart_required"] != true {
		t.Fatal("listen change not reported")
	}
	for _, source := range []string{"cli", "mcp", ""} {
		call(source, "mesh_credentials", nil, false)
		call(source, "hosts_update", nil, false)
	}
	secret := e.store.Settings().MeshSecret
	if bytes.Contains(call("ui", "settings", nil, true), []byte(secret)) || !bytes.Contains(call("ui", "mesh_credentials", nil, true), []byte(secret)) {
		t.Fatal("credential scope")
	}
	remote, _, _ := launch(t)
	cfg := remote.store.Settings()
	call("ui", "hosts_add", map[string]any{"code": cfg.Code(remote.Addr())}, true)
	call("ui", "hosts_update", map[string]any{"node_id": cfg.NodeID, "alias": "测试-站"}, true)
	call("ui", "hosts_update", map[string]any{"node_id": cfg.NodeID, "code": e.store.Settings().Code(e.Addr())}, false)
	cfg.Token = config.Secret()
	call("ui", "hosts_update", map[string]any{"node_id": cfg.NodeID, "code": cfg.Code(remote.Addr())}, true)
	if h, found := e.store.Find("测试-站"); !found || h.Token != cfg.Token {
		t.Fatal("refresh did not preserve alias")
	}
	events, err := e.log.Query(audit.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, r := range events {
		counts[r.Source+"/"+r.Action]++
	}
	if counts["ui/settings"] != 1 || counts["ui/audit_query"] != 0 || counts["cli/settings"] != 1 || counts["mcp/audit_query"] != 1 || counts["ui/settings_update"] != 1 || counts["ui/hosts_update"] != 3 || counts["ui/mesh_credentials"] != 1 {
		t.Fatal(counts)
	}
	data, _ := json.Marshal(events)
	for _, value := range []string{secret, cfg.Token, cfg.MeshSecret, "octact://connect?"} {
		if bytes.Contains(data, []byte(value)) {
			t.Fatal("secret in audit")
		}
	}
}

func TestWindowShowScopeAndStop(t *testing.T) {
	e, rt, _ := launch(t)
	ctx := t.Context()
	if _, err := rt.Call(ctx, "ui", "window_show", nil); err == nil || err.Error() != "ERR_HEADLESS_DISPLAY" {
		t.Fatal(err)
	}
	if e.settingsPayload()["tray_supported"] != false {
		t.Fatal("headless tray")
	}
	shutdown, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := e.Stop(shutdown); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "runtime.json")); !os.IsNotExist(err) {
		t.Fatalf("runtime retained: %v", err)
	}
	desk := New(fixture{}, e.dir, "test")
	var calls atomic.Int32
	desk.AttachWindow(func(context.Context) error { calls.Add(1); return nil }, func() bool { return true })
	if err := desk.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer desk.Stop(ctx)
	client, err := localapi.Client(fixture{}, e.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"cli", "mcp", "", "peer", "UI"} {
		if _, err := client.Call(ctx, source, "window_show", nil); err == nil {
			t.Fatalf("allowed %q", source)
		}
	}
	if isRemoteCallable("window_show") {
		t.Fatal("remote window control")
	}
	if _, err := client.Call(ctx, "ui", "window_show", json.RawMessage(`{"host":"remote"}`)); err == nil {
		t.Fatal("unexpected arguments")
	}
	if _, err := client.Call(ctx, "ui", "window_show", nil); err != nil || calls.Load() != 1 {
		t.Fatal(err, calls.Load())
	}
	if !desk.CloseToTray() || desk.settingsPayload()["tray_supported"] != true {
		t.Fatal("tray not reported")
	}
	for _, bad := range []string{`{"tray_supported":false}`, `{"close_behavior":"invalid"}`} {
		if _, err := client.Call(ctx, "ui", "settings_update", json.RawMessage(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	if _, err := client.Call(ctx, "ui", "settings_update", json.RawMessage(`{"close_behavior":"exit"}`)); err != nil || desk.CloseToTray() {
		t.Fatal("exit not applied", err)
	}
}
