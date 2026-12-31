package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/protocol"
)

// Even when the adapter also implements Network, LANOnly must win.
type statusHost struct {
	fixture
	public           atomic.Int32
	dials, listeners atomic.Int32
}

func (*statusHost) StatusOnly() bool { return true }
func (*statusHost) LANSource(addr string) (string, error) {
	if addr != "127.0.0.1:0" {
		return "", config.ErrInvalid
	}
	return addr, nil
}
func (h *statusHost) ListenLAN(ctx context.Context, addr string) (net.Listener, error) {
	h.listeners.Add(1)
	if addr != "127.0.0.1:0" {
		return nil, net.ErrClosed
	}
	return (&net.ListenConfig{}).Listen(ctx, "tcp4", addr)
}
func (h *statusHost) DialLAN(ctx context.Context, local, remote string) (net.Conn, error) {
	h.dials.Add(1)
	ap, err := netip.ParseAddrPort(remote)
	if err != nil || !ap.Addr().IsLoopback() || !strings.HasPrefix(local, "127.0.0.1:") {
		return nil, net.ErrClosed
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp4", remote)
}
func (h *statusHost) DialPhysical(context.Context, netip.AddrPort) (net.Conn, error) {
	h.public.Add(1)
	return nil, net.ErrClosed
}
func (h *statusHost) ListenPhysical(context.Context, netip.Addr, uint16) (*net.UDPConn, error) {
	h.public.Add(1)
	return nil, net.ErrClosed
}
func (h *statusHost) WatchNetwork(context.Context, func()) error {
	h.public.Add(1)
	return net.ErrClosed
}

func TestLANOnlyLegacySettings(t *testing.T) {
	dir := t.TempDir()
	h := new(statusHost)
	store, err := config.Open(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg := store.Settings(); cfg.EasyTierEnabled || len(cfg.RelayPeers) != 0 || cfg.ListenAddr != "127.0.0.1:0" {
		t.Fatal("unsafe fresh configuration")
	}
	if err = store.Update(func(c *config.Settings) {
		c.EasyTierEnabled = true
		c.RelayPeers = []string{"tcp://relay.invalid:1234"}
	}); err != nil {
		t.Fatal(err)
	}
	old := store.Settings()
	old.NodeID = config.NodeID([]byte("legacy peer"))
	if _, err = store.AddCode(old.Code("relay.invalid:1234"), "unreachable"); err != nil {
		t.Fatal(err)
	}
	store.Close()
	path := filepath.Join(dir, "config.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	e := New(h, dir, "test")
	if err = e.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer e.Stop(t.Context())
	if e.mesh != nil || e.direct != nil || e.dialer.MeshDial != nil || e.dialer.PrepareMesh != nil || e.networkPort() != nil {
		t.Fatal("unexpected network capabilities")
	}
	if err := New(h, dir, "test").ServeMCP(t.Context(), io.NopCloser(strings.NewReader("")), io.Discard); err != nil {
		t.Fatal("running stdio", err)
	}
	rt, err := localapi.Client(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	badRuntime := rt
	badRuntime.Token = config.Secret()
	if _, err := badRuntime.Call(t.Context(), "mcp", "hosts_list", nil); err == nil || err.Error() != protocol.ErrAuth.Error() {
		t.Fatal("wrong local auth error", err)
	}
	for _, action := range []string{"audit_query", "hosts_delete", "connection_code", "reset_token", "shutdown"} {
		if _, err := rt.Call(t.Context(), "mcp", action, nil); err == nil || err.Error() != protocol.ErrUnavailable.Error() {
			t.Errorf("local API accepted %s from MCP", action)
		}
		if _, err := e.dispatch(t.Context(), "mcp", action, []byte("{}")); err != protocol.ErrUnavailable {
			t.Errorf("dispatch accepted %s from MCP", action)
		}
	}
	for _, action := range []string{"settings_update", "hosts_update", "mesh_credentials", "exec", "pty_open", "fs_read", "tunnel_open", "setup_apply", "mcp"} {
		if _, err := rt.Call(t.Context(), "ui", action, []byte(`{"easytier_enabled":true}`)); err == nil || err.Error() != protocol.ErrUnavailable.Error() {
			t.Errorf("%s: %v", action, err)
		}
	}
	if _, err := rt.Call(t.Context(), "cli", "hosts_add", []byte(`{"addr":"relay.invalid:1234","token":"secret"}`)); err == nil || err.Error() != protocol.ErrParams.Error() {
		t.Fatal("unpinned manual pairing", err)
	}
	st := callJSON(t, rt, "host_status", map[string]any{})
	if st["mesh_ip"] != "" || st["easytier_enabled"] != false || st["easytier_connected"] != false {
		t.Fatal("advertised disabled mesh")
	}
	settings := callJSON(t, rt, "settings", map[string]any{})
	if settings["lan_only"] != true || settings["easytier_configured"] != true || settings["easytier_enabled"] != false {
		t.Fatal("stored settings confused with running mode")
	}
	entries, err := e.listHosts(t.Context(), "cli", true)
	if err != nil || len(entries) != 2 || entries[1].Online || entries[1].Error != errOffline.Error() {
		t.Fatal("legacy address was not refused", err)
	}
	if err = e.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) || h.public.Load() != 0 {
		t.Fatal("configuration changed or public networking attempted")
	}
}

func TestLANOnlyPairing(t *testing.T) {
	a, api, _ := launchWithHost(t, new(statusHost))
	b, peer, _ := launch(t) // the existing full node, with mesh off
	code := callJSON(t, api, "connection_code", map[string]any{})["code"].(string)
	for _, key := range []string{"mesh=", "mkey=", "mip="} {
		if strings.Contains(code, key) {
			t.Fatal("unexpected mesh field")
		}
	}
	callJSON(t, peer, "hosts_add", map[string]any{"code": code, "alias": "甲"})
	if callJSON(t, peer, "host_status", map[string]any{"host": "甲"})["node_id"] != a.store.Settings().NodeID || len(a.store.Hosts()) != 0 {
		t.Fatal("reverse status or independent registration")
	}
	cfg := b.store.Settings()
	add := func(code string) error {
		data, _ := json.Marshal(map[string]string{"code": code, "alias": "乙 🐙"})
		_, err := api.Call(t.Context(), "cli", "hosts_add", data)
		return err
	}
	if err := add(cfg.Code(b.addr)); err != nil {
		t.Fatal(err)
	}
	saved, ok := a.store.Find("乙 🐙")
	if !ok || saved.MeshName != "" || saved.MeshSecret != "" || saved.MeshIP != "" {
		t.Fatal("legacy code not reduced to LAN")
	}
	bad := cfg
	bad.Token = config.Secret()
	for _, code := range []string{bad.LANCode(b.addr), strings.Replace(cfg.LANCode(b.addr), cfg.NodeID, config.NodeID([]byte("wrong")), 1)} {
		if err := add(code); err == nil || err.Error() != errAuth.Error() {
			t.Fatal("bad credentials", err)
		}
	}
	if got, ok := a.store.Find("乙 🐙"); !ok || got != saved {
		t.Fatal("failed refresh changed pairing")
	}
	if st, mode, err := a.remoteStatus(t.Context(), saved); err != nil || mode != "lan" || st.NodeID != cfg.NodeID || st.TransportProtocol != "tcp" {
		t.Fatal("LAN status", err)
	}
	if err := b.resetToken(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.remoteStatus(t.Context(), saved); !errors.Is(err, errAuth) {
		t.Fatal("revoked token", err)
	}
}

func TestLANOnlyInboundBoundary(t *testing.T) {
	e, _, _ := launchWithHost(t, new(statusHost))
	cfg := e.store.Settings()
	tr := &http.Transport{TLSClientConfig: pinnedTLSConfig(cfg.NodeID)}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 3 * time.Second}
	for _, path := range []string{"/v2/status", "/v2/rpc/host_status", "/v2/rpc/exec", "/v2/mcp", "/v2/rpc/hosts_list", "/v2/rpc/setup_apply", "/v2/rpc/connection_code", "/v2/rpc/shutdown", "/v2/direct", "/v2/stream/tunnel", "/v2/stream/fs", blockPath + "part"} {
		method := "POST"
		if path == "/v2/status" || path == "/v2/stream/fs" {
			method = "GET"
		}
		req, err := http.NewRequestWithContext(t.Context(), method, "https://"+e.addr+path, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.Header.Get(featureHeader) != "" || res.Header.Get(syncHeader) != "" || bytes.Contains(body, []byte(cfg.Token)) {
			t.Fatal("unexpected peer response", path)
		}
		if path == "/v2/status" || path == "/v2/rpc/host_status" {
			if res.StatusCode != 200 || !bytes.Contains(body, []byte(cfg.NodeID)) {
				t.Error("status denied", path)
			}
		} else if res.StatusCode != 400 || !bytes.Contains(body, []byte(protocol.ErrUnavailable)) {
			t.Error("expected ERR_UNAVAILABLE", path)
		}
	}
}
