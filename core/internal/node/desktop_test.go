package node

import (
	"bytes"
	"encoding/json"
	"testing"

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
