//go:build octact_native

package node

import (
	"bytes"
	"context"
	"crypto/tls"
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
	"octact/core/internal/transport"
)

// Unlike the Darwin fixture this is a full business node. A platform adapter
// is present so an accidental physical route, DNS or watch request is visible.
type nativeHost struct {
	fixture
	calls atomic.Int32
}

func (h *nativeHost) DialPhysical(context.Context, netip.AddrPort) (net.Conn, error) {
	h.calls.Add(1)
	return nil, net.ErrClosed
}
func (h *nativeHost) ListenPhysical(context.Context, netip.Addr, uint16) (*net.UDPConn, error) {
	h.calls.Add(1)
	return nil, net.ErrClosed
}
func (h *nativeHost) WatchNetwork(context.Context, func()) error {
	h.calls.Add(1)
	return net.ErrClosed
}

func TestNativeColdStart(t *testing.T) {
	trap, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer trap.Close()
	for _, key := range []string{"ALL_PROXY", "HTTP_PROXY", "HTTPS_PROXY"} {
		t.Setenv(key, "http://"+trap.Addr().String())
	}
	peer, _, _ := launch(t)
	h := new(nativeHost)
	dir := t.TempDir()
	store, err := config.Open(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Update(func(c *config.Settings) {
		c.ListenAddr = "127.0.0.1:0"
		c.EasyTierEnabled = true
		c.RelayPeers = []string{"tcp://" + trap.Addr().String()}
	}); err != nil {
		t.Fatal(err)
	}
	old, err := store.AddCode(peer.store.Settings().Code(peer.addr), "测试 🐙")
	if err != nil || old.MeshSecret == "" {
		t.Fatal("legacy pairing missing")
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	read := func() []byte {
		data, err := os.ReadFile(filepath.Join(dir, "config.json"))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	before := read()
	check := func(e *Engine) {
		t.Helper()
		if e.mesh != nil || e.direct != nil || e.dialer == nil || e.dialer.MeshDial != nil || e.dialer.PrepareMesh != nil || e.networkPort() != nil {
			t.Fatal("legacy stack initialized")
		}
		pc := e.newPeerClient(old)
		defer pc.closeIdle()
		if pc.pools[lan] == nil || pc.pools[mesh] != nil || pc.pools[direct] != nil {
			t.Fatal("legacy path installed")
		}
	}
	stdio := New(h, dir, "test")
	if err = stdio.ServeMCP(t.Context(), io.NopCloser(strings.NewReader("")), io.Discard); err != nil {
		t.Fatal(err)
	}
	check(stdio)
	if stdio.api != nil || stdio.server != nil {
		t.Fatal("standalone listener")
	}
	e := New(h, dir, "test")
	if err = e.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer e.Stop(t.Context())
	check(e)
	if !bytes.Equal(before, read()) {
		t.Fatal("cold start rewrote preferences")
	}
	rt, err := localapi.Client(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	code := callJSON(t, rt, "connection_code", result{})["code"].(string)
	if exported, err := config.Parse(code); err != nil || exported.MeshName != "" || exported.MeshIP != "" || exported.MeshSecret != "" {
		t.Fatal("native export leaked legacy settings")
	}
	for _, on := range []bool{false, true} {
		s := callJSON(t, rt, "settings_update", result{"easytier_enabled": on})
		if s["easytier_configured"] != on || s["easytier_enabled"] != false || s["easytier_connected"] != false || s["mesh_ip"] != "" {
			t.Fatal("runtime status inaccurate")
		}
		check(e)
	}
	args, _ := json.Marshal(result{"addr": trap.Addr().String(), "token": config.Secret()})
	if _, err = rt.Call(t.Context(), "cli", "hosts_add", args); err == nil {
		t.Fatal("implicit trust enabled")
	}
	status, via, err := e.remoteStatus(t.Context(), old)
	if err != nil || via != "lan" || status.NodeID != old.NodeID || status.TransportProtocol != "tcp" || status.MeshIP != "" || status.EasyTierEnabled {
		t.Fatal("legacy code did not select TCP", err)
	}
	pc := e.getPeerClient(old)
	if !pc.blocks.Load() || !pc.delta.Load() {
		t.Fatal("TCP business features unavailable")
	}
	req, _ := http.NewRequestWithContext(t.Context(), "POST", "https://"+old.LANAddr+"/v2/direct", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+old.Token)
	setPeerHeaders(req, e.store.Settings())
	res, _, err := pc.roundTrip(req, control)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 404 || res.TLS == nil || res.TLS.Version != tls.VersionTLS13 || !config.MatchesPeer(*res.TLS, old.NodeID) {
		t.Fatal("unexpected upgrade or TLS state")
	}
	if got := transport.Gather(t.Context(), h, netip.MustParseAddr("127.0.0.1"), true); len(got.Addresses()) != 0 {
		got.Close()
		t.Fatal("UDP discovery enabled")
	}
	if _, err = transport.ResolvePublic(t.Context(), h, "stun.cloudflare.com", false); err == nil {
		t.Fatal("public resolution enabled")
	}
	if err = e.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if h.calls.Load() != 0 {
		t.Fatal("physical networking invoked")
	}
	trap.SetDeadline(time.Now().Add(50 * time.Millisecond))
	if c, err := trap.Accept(); err == nil {
		c.Close()
		t.Fatal("proxy, relay or unpinned target contacted")
	} else if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal(err)
	}
	t.Log("standalone and server cold start: physical calls=0, proxy/relay/unpinned accepts=0, verified v2 TCP/TLS 1.3")
}

func TestNativeAuthStopsDial(t *testing.T) {
	a, _, _ := launch(t)
	b, _, _ := launch(t)
	target, err := config.Parse(b.store.Settings().Code(b.addr))
	if err != nil {
		t.Fatal(err)
	}
	var tcp, other atomic.Int32
	dial := a.dialer.LANDial
	a.dialer.LANDial = func(ctx context.Context, addr string) (net.Conn, error) {
		if addr != b.addr {
			other.Add(1)
			return nil, net.ErrClosed
		}
		tcp.Add(1)
		return dial(ctx, addr)
	}
	a.dialer.MeshDial = func(context.Context, config.Host) (net.Conn, error) { other.Add(1); return nil, net.ErrClosed }
	for _, pin := range []bool{true, false} {
		bad := target
		if pin {
			bad.NodeID = config.NodeID([]byte("wrong"))
		} else {
			bad.Token = config.Secret()
		}
		if _, _, err := a.remoteStatus(t.Context(), bad); !errors.Is(err, errAuth) {
			t.Fatal(err)
		}
		if pc := a.getPeerClient(bad); pc.pools[mesh] != nil || pc.pools[direct] != nil || pc.blocks.Load() || pc.delta.Load() {
			t.Fatal("unauthorized fallback or cached capabilities")
		}
	}
	if tcp.Load() != 2 || other.Load() != 0 {
		t.Fatal("unexpected dial counts", tcp.Load(), other.Load())
	}
}

func TestNativeRefusesLegacyRuntime(t *testing.T) {
	e, rt, _ := launch(t)
	// Simulate a legacy restart at the same local path. A missing marker
	// must fail before any operation, including the stdio backend probe.
	raw, err := json.Marshal(rt)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(e.dir, "runtime.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = localapi.Client(fixture{}, e.dir); err == nil {
		t.Fatal("legacy local backend accepted")
	}
	err = New(fixture{}, e.dir, "test").ServeMCP(t.Context(), io.NopCloser(strings.NewReader("")), io.Discard)
	if err == nil || err.Error() != "ERR_UNAVAILABLE" {
		t.Fatal("wrong stdio backend", err)
	}
}
