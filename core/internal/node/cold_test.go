package node

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/config"
)

func TestColdMeshStillDialsDuringCooldown(t *testing.T) {
	e, h, calls := adaptivePair(t, nil)
	pc := e.getPeerClient(h)
	for range 7 {
		pc.failed(lan, statusProbe, true)
		pc.failed(mesh, statusProbe, true)
	}
	if d := time.Until(pc.paths[mesh].connect.retry); d > 300*time.Millisecond {
		t.Fatalf("cold mesh backed off %v", d)
	}
	if _, p, err := e.remoteStatus(t.Context(), h); err != nil || p != "easytier" || calls.Load() != 1 {
		t.Fatalf("no mesh trial: %v %s calls=%d", err, p, calls.Load())
	}
	pc.failed(mesh, control, true)
	pc.failed(mesh, control, true)
	if time.Until(pc.paths[mesh].connect.retry) < 3*time.Second {
		t.Fatal("steady failures bypass cooldown")
	}
}

func TestAllCoolingTriesEarliestDeadline(t *testing.T) {
	e, h, _ := adaptivePair(t, nil)
	h.LANAddr = "192.0.2.1:7680"
	pc := e.getPeerClient(h)
	now := time.Now()
	pc.paths[lan].connect.retry = now.Add(10 * time.Second)
	pc.paths[mesh].connect.retry = now.Add(time.Second)
	for _, flow := range []traffic{statusProbe, control, upload, download} {
		if got := pc.order(flow, now); len(got) == 0 || got[0] != mesh {
			t.Fatal(got)
		}
	}
	pc.paths[mesh].usage[upload].retry = now.Add(time.Minute)
	if pc.order(upload, now)[0] != lan {
		t.Fatal("ignored flow-specific deadline")
	}
}

func TestUpgradeRetriesAndPrioritizesControl(t *testing.T) {
	if NativeOnly {
		t.Skip("legacy QUIC upgrade is excluded from octact_native")
	}
	a, _, _ := launch(t)
	b, _, _ := launch(t)
	var attempts atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/direct" && attempts.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		b.handlePeer(w, r)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{b.store.Certificate()}, MinVersion: tls.VersionTLS13}
	srv.Config.ConnContext = peerConnContext
	srv.StartTLS()
	defer srv.Close()
	cfg := b.store.Settings()
	h := config.Host{NodeID: cfg.NodeID, Token: cfg.Token, LANAddr: srv.Listener.Addr().String(), MeshName: "test", MeshIP: "10.79.67.2", MeshSecret: config.Secret()}
	a.dialer.MeshDial = func(ctx context.Context, _ config.Host) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", h.LANAddr)
	}
	a.dialer.MeshEnabled = func() bool { return true }
	pc := a.getPeerClient(h)
	pc.failed(lan, statusProbe, true)
	if _, p, err := a.remoteStatus(t.Context(), h); err != nil || p != "easytier" {
		t.Fatal(p, err)
	}
	pc.failed(mesh, upload, false)
	// Use the loopback transport in place of WAN discovery. The receiver
	// intentionally drops the first negotiation; no business call is replayed.
	loop := netip.MustParseAddr("127.0.0.1")
	pc.tryDirect(lan, loop, loop)
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) && pc.order(control, time.Now())[0] != direct {
		time.Sleep(20 * time.Millisecond)
	}
	pc.mu.Lock()
	ready := pc.session != nil && pc.paths[mesh].usage[upload].retry.IsZero() && pc.paths[lan].connect.retry.IsZero()
	for _, flow := range []traffic{control, statusProbe} {
		pc.paths[mesh].usage[flow].success(time.Millisecond)
		pc.paths[direct].usage[flow].success(3 * time.Second)
	}
	pc.mu.Unlock()
	if !ready || attempts.Load() != 2 {
		t.Fatalf("upgrade=%v attempts=%d", ready, attempts.Load())
	}
	for _, flow := range []traffic{control, statusProbe} {
		if pc.order(flow, time.Now())[0] != direct {
			t.Fatalf("control demoted %d", flow)
		}
	}
}
