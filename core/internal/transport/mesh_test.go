//go:build !octact_native

package transport

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/config"
)

func TestBuildMeshTOMLAndRelayResolution(t *testing.T) {
	lookup := func(_ context.Context, _, host string) ([]netip.Addr, error) {
		switch host {
		case "relay1.example":
			return []netip.Addr{netip.MustParseAddr("203.0.113.10")}, nil
		case "relay2.example":
			return []netip.Addr{netip.MustParseAddr("198.51.100.20")}, nil
		default:
			return nil, errors.New("nxdomain")
		}
	}
	peers := resolveRelayPeers(t.Context(), []string{"tcp://relay1.example:11010", "tcp://192.0.2.5:12000", "udp://relay2.example:11011"}, lookup)
	if len(peers) != 3 {
		t.Fatalf("expected 3 resolved peers, got %d", len(peers))
	}
	toml := buildMeshTOML(MeshConfig{
		Hostname:   "workstation",
		MeshName:   "team-alpha",
		MeshSecret: "secret-key",
		IPv4:       "10.79.67.42",
	}, peers)
	for _, want := range []string{
		`hostname="workstation"`,
		`ipv4="10.79.67.42/24"`,
		`network_name="team-alpha"`,
		`network_secret="secret-key"`,
		`uri="tcp://203.0.113.10:11010"`,
		`uri="tcp://192.0.2.5:12000"`,
		`uri="udp://198.51.100.20:11011"`,
		`enable_encryption=true`,
	} {
		if !strings.Contains(toml, want) {
			t.Errorf("missing %s in TOML:\n%s", want, toml)
		}
	}
}

func TestPeerDialerPrefersLANAndFallsBackToEasyTier(t *testing.T) {
	h := config.Host{
		Alias:      "remote-a",
		NodeID:     config.NodeID([]byte("remote-a")),
		LANAddr:    "192.0.2.99:7680",
		MeshName:   "team-alpha",
		MeshSecret: config.Secret(),
		MeshIP:     "10.79.67.15",
		Token:      config.Secret(),
	}

	// Case 1: LAN succeeds -> returns "lan" and never calls MeshDial.
	meshCalled := false
	d := &PeerDialer{
		LANTimeout: 100 * time.Millisecond,
		LANDial: func(_ context.Context, addr string) (net.Conn, error) {
			a, b := net.Pipe()
			b.Close()
			return a, nil
		},
		MeshDial: func(context.Context, config.Host) (net.Conn, error) {
			meshCalled = true
			return nil, errors.New("should not dial mesh")
		},
	}
	c, mode, err := d.Dial(t.Context(), h)
	if err != nil || mode != "lan" || meshCalled {
		t.Fatalf("lan case failed: mode=%q err=%v meshCalled=%v", mode, err, meshCalled)
	}
	c.Close()

	// Case 2: LAN times out -> falls back seamlessly to EasyTier mesh.
	var lanElapsed time.Duration
	d2 := &PeerDialer{
		LANTimeout: 80 * time.Millisecond,
		LANDial: func(ctx context.Context, _ string) (net.Conn, error) {
			start := time.Now()
			<-ctx.Done()
			lanElapsed = time.Since(start)
			return nil, ctx.Err()
		},
		MeshDial: func(_ context.Context, got config.Host) (net.Conn, error) {
			if got.MeshIP != "10.79.67.15" {
				return nil, errors.New("wrong mesh ip")
			}
			a, b := net.Pipe()
			b.Close()
			return a, nil
		},
	}
	c, mode, err = d2.Dial(t.Context(), h)
	if err != nil || mode != "easytier" {
		t.Fatalf("fallback case failed: mode=%q err=%v", mode, err)
	}
	c.Close()
	if lanElapsed < 50*time.Millisecond || lanElapsed > 500*time.Millisecond {
		t.Fatalf("unexpected LAN timeout duration: %v", lanElapsed)
	}

	// Case 3: Both fail -> ERR_NODE_UNREACHABLE.
	d3 := &PeerDialer{
		LANTimeout: 30 * time.Millisecond,
		LANDial:    func(context.Context, string) (net.Conn, error) { return nil, errors.New("refused") },
		MeshDial:   func(context.Context, config.Host) (net.Conn, error) { return nil, errors.New("mesh down") },
	}
	if _, _, err := d3.Dial(t.Context(), h); err == nil || err.Error() != "ERR_NODE_UNREACHABLE" {
		t.Fatalf("expected ERR_NODE_UNREACHABLE, got %v", err)
	}
}

func TestMeshSupervisorNonBlockingOfflineRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var attempts atomic.Int32
	sup := NewMeshSupervisor(ctx, config.NodeID([]byte("local")), nil)
	sup.openFn = func(ctx context.Context, _ MeshConfig) (*Mesh, error) {
		attempts.Add(1)
		return nil, errors.New("offline relay")
	}
	start := time.Now()
	sup.Start(true, MeshConfig{
		Hostname:   "local",
		MeshName:   "team-alpha",
		MeshSecret: config.Secret(),
		IPv4:       "10.79.67.2",
	})
	if time.Since(start) > 200*time.Millisecond {
		t.Fatalf("Start blocked when relay offline: %v", time.Since(start))
	}
	deadline := time.Now().Add(time.Second)
	for attempts.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if attempts.Load() == 0 || sup.Connected() {
		t.Fatalf("expected async retry with connected=false, attempts=%d connected=%v", attempts.Load(), sup.Connected())
	}
	sup.Close()
}

func TestMeshSupervisorConcurrentForeignDialReusesFirstInstance(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	sup := NewMeshSupervisor(ctx, config.NodeID([]byte("local")), nil)
	primarySecret := config.Secret()
	foreignSecret := config.Secret()

	type fakeMeshRecord struct {
		mesh   *Mesh
		closed atomic.Bool
		dials  atomic.Int32
		fail   atomic.Bool
	}

	var mu sync.Mutex
	var foreignMeshes []*fakeMeshRecord
	openGate := make(chan struct{})
	firstEntered := make(chan struct{}, 1)

	sup.openFn = func(openCtx context.Context, cfg MeshConfig) (*Mesh, error) {
		if cfg.MeshName == "primary-mesh" {
			// Keep primary offline so only foreign mesh dialing is exercised.
			<-openCtx.Done()
			return nil, openCtx.Err()
		}
		select {
		case firstEntered <- struct{}{}:
		default:
		}
		select {
		case <-openGate:
		case <-openCtx.Done():
			return nil, openCtx.Err()
		}
		rec := &fakeMeshRecord{}
		rec.mesh = &Mesh{
			cfg: cfg,
			dialFn: func(_ context.Context, _ string, _ int) (net.Conn, error) {
				if rec.closed.Load() {
					return nil, net.ErrClosed
				}
				if rec.fail.Load() {
					return nil, errors.New("stale mesh")
				}
				rec.dials.Add(1)
				a, b := net.Pipe()
				_ = b.Close()
				return a, nil
			},
			closeFn: func() error {
				rec.closed.Store(true)
				return nil
			},
		}
		mu.Lock()
		foreignMeshes = append(foreignMeshes, rec)
		mu.Unlock()
		return rec.mesh, nil
	}

	sup.Start(true, MeshConfig{
		Hostname:   "local",
		MeshName:   "primary-mesh",
		MeshSecret: primarySecret,
		IPv4:       "10.79.67.2",
	})
	defer sup.Close()

	foreignHost := config.Host{
		Alias:      "remote-foreign",
		NodeID:     config.NodeID([]byte("remote-foreign")),
		MeshName:   "foreign-mesh",
		MeshSecret: foreignSecret,
		MeshIP:     "10.79.67.55",
	}

	const concurrency = 6
	var wg sync.WaitGroup
	errs := make(chan error, concurrency)
	for i := 0; i < concurrency; i++ {
		wg.Go(func() {
			c, err := sup.DialMesh(t.Context(), foreignHost)
			if err != nil {
				errs <- err
				return
			}
			_ = c.Close()
		})
	}
	<-firstEntered
	time.Sleep(30 * time.Millisecond)
	close(openGate)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent DialMesh failed: %v", err)
	}

	mu.Lock()
	created := len(foreignMeshes)
	first := foreignMeshes[0]
	mu.Unlock()
	if created != 1 {
		t.Fatalf("expected 1 singleflight foreign mesh open, got %d", created)
	}
	if first.closed.Load() {
		t.Fatal("active first foreign mesh instance was closed during concurrent dial")
	}
	if first.dials.Load() != concurrency {
		t.Fatalf("expected all %d concurrent dials on shared instance, got %d", concurrency, first.dials.Load())
	}

	// Simulate stale cached mesh failing under concurrent fallback: must replace once and keep replacement alive.
	first.fail.Store(true)
	errs2 := make(chan error, concurrency)
	for i := 0; i < concurrency; i++ {
		wg.Go(func() {
			c, err := sup.DialMesh(t.Context(), foreignHost)
			if err != nil {
				errs2 <- err
				return
			}
			_ = c.Close()
		})
	}
	wg.Wait()
	close(errs2)
	for err := range errs2 {
		t.Fatalf("concurrent reconnect DialMesh failed: %v", err)
	}
	mu.Lock()
	totalCreated := len(foreignMeshes)
	second := foreignMeshes[1]
	mu.Unlock()
	if totalCreated != 2 {
		t.Fatalf("expected exactly 1 replacement mesh open, total=%d", totalCreated)
	}
	if !first.closed.Load() {
		t.Fatal("stale replaced mesh should be closed")
	}
	if second.closed.Load() {
		t.Fatal("active replacement mesh must not be closed by concurrent dialers")
	}
	if second.dials.Load() != concurrency {
		t.Fatalf("expected all %d dials on replacement mesh, got %d", concurrency, second.dials.Load())
	}
}

func TestMeshSupervisorWaitsForSameNetwork(t *testing.T) {
	sup := NewMeshSupervisor(t.Context(), config.NodeID([]byte("local")), nil)
	defer sup.Close()
	started := make(chan struct{})
	var opens atomic.Int32
	sup.openFn = func(ctx context.Context, _ MeshConfig) (*Mesh, error) {
		if opens.Add(1) == 1 {
			close(started)
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	cfg := MeshConfig{MeshName: "sandbox", MeshSecret: config.Secret(), IPv4: "10.79.67.2"}
	sup.Start(true, cfg)
	<-started
	host := config.Host{MeshName: cfg.MeshName, MeshSecret: cfg.MeshSecret, MeshIP: "10.79.67.3"}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := sup.DialMesh(ctx, host); err == nil {
		t.Fatal("unexpected connection")
	}
	if opens.Load() != 1 {
		t.Fatalf("same network started %d instances", opens.Load())
	}
	finished := make(chan error, 1)
	go func() { _, err := sup.DialMesh(t.Context(), host); finished <- err }()
	sup.Close()
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("connected after shutdown")
		}
	case <-time.After(time.Second):
		t.Fatal("dial hung after shutdown")
	}
}

func TestMeshSupervisorFailedForeignDialPreservesLiveStream(t *testing.T) {
	for _, name := range []string{"cancel", "cancel-idle", "offline-peer"} {
		t.Run(name, func(t *testing.T) {
			sup := NewMeshSupervisor(t.Context(), config.NodeID([]byte("local")), nil)
			var opened atomic.Int32
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			live, peer := net.Pipe()
			defer peer.Close()
			sup.openFn = func(run context.Context, cfg MeshConfig) (*Mesh, error) {
				if cfg.MeshName == "local" {
					<-run.Done()
					return nil, run.Err()
				}
				first := opened.Add(1) == 1
				return &Mesh{dialFn: func(call context.Context, ip string, port int) (net.Conn, error) {
					if ip == "10.79.67.8" {
						return live, nil
					}
					if strings.HasPrefix(name, "cancel") {
						cancel()
						return nil, context.Canceled
					}
					return nil, errors.New("peer offline")
				}, closeFn: func() error {
					if first {
						return live.Close()
					}
					return nil
				}}, nil
			}
			sup.Start(true, MeshConfig{MeshName: "local", MeshSecret: config.Secret()})
			defer sup.Close()
			host := config.Host{MeshName: "foreign", MeshSecret: config.Secret(), MeshIP: "10.79.67.8"}
			c, err := sup.DialMesh(t.Context(), host)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if name == "cancel-idle" {
				_ = c.Close()
				_ = c.Close()
			}
			host.MeshIP = "10.79.67.9"
			if _, err := sup.DialMesh(ctx, host); err == nil {
				t.Fatal("unexpected connection")
			}
			sup.wg.Wait()
			if n := opened.Load(); n != 1 {
				t.Errorf("failed dial opened %d instances", n)
			}
			if name == "cancel-idle" {
				sup.mu.Lock()
				refs := sup.clients[host.MeshName+"\x00"+host.MeshSecret].clientConns
				sup.mu.Unlock()
				if refs != 0 {
					t.Fatalf("unbalanced connection count after repeated close: %d", refs)
				}
				return
			}
			_ = c.SetReadDeadline(time.Now().Add(time.Second))
			go func() { _, _ = peer.Write([]byte{42}) }()
			var b [1]byte
			if n, e := c.Read(b[:]); n != 1 || e != nil || b[0] != 42 {
				t.Fatalf("live stream lost: %d %v", n, e)
			}
		})
	}
}

func TestAdaptiveRelayUsesCurrentSystemMapping(t *testing.T) {
	old := netip.MustParseAddr("198.18.1.5")
	changed := netip.MustParseAddr("198.18.2.9")
	var calls int
	current := old
	s := meshSockets{allowed: []resolvedPeer{{Scheme: "tcp", Hostname: "bootstrap.example", IP: old, Port: 11010}}, lookup: func(ctx context.Context, network, name string) ([]netip.Addr, error) {
		calls++
		if network != "ip4" || name != "bootstrap.example" {
			t.Fatal("unapproved name")
		}
		if !current.IsValid() {
			return nil, net.ErrClosed
		}
		return []netip.Addr{current}, nil
	}}
	if ap, err := s.relayTarget(t.Context(), old, 11010); err != nil || ap.Addr() != old {
		t.Fatal("mapped address rejected")
	}
	current = changed
	if ap, err := s.relayTarget(t.Context(), old, 11010); err != nil || ap.Addr() != changed {
		t.Fatal("stale resolution", ap, err)
	}
	current = netip.Addr{}
	if _, err := s.relayTarget(t.Context(), old, 11010); err == nil {
		t.Fatal("reused stale mapping")
	}
	if _, err := s.relayTarget(t.Context(), changed, 11010); err == nil {
		t.Fatal("unapproved connector")
	}
	if _, err := s.relayTarget(t.Context(), old, 11012); err == nil || calls != 3 {
		t.Fatal("unapproved port or DNS lookup")
	}
}
func TestAdaptiveMeshRefreshProtectsActiveConnection(t *testing.T) {
	s := NewMeshSupervisor(t.Context(), config.NodeID([]byte("local")), nil)
	var starts, closed atomic.Int32
	s.openFn = func(ctx context.Context, c MeshConfig) (*Mesh, error) {
		starts.Add(1)
		return &Mesh{cfg: c, dialFn: func(context.Context, string, int) (net.Conn, error) { a, b := net.Pipe(); b.Close(); return a, nil }, closeFn: func() error { closed.Add(1); return nil }}, nil
	}
	s.StartClient(MeshConfig{})
	defer s.Close()
	h := config.Host{NodeID: "target", MeshName: "group", MeshSecret: config.Secret(), MeshIP: "10.79.67.2"}
	c, err := s.DialMesh(t.Context(), h)
	if err != nil {
		t.Fatal(err)
	}
	s.RefreshIdle(config.Host{})
	if closed.Load() != 0 {
		t.Fatal("active instance was closed")
	}
	c.Close()
	s.RefreshIdle(h)
	if closed.Load() != 1 {
		t.Fatal("idle instance not released")
	}
	next, err := s.DialMesh(t.Context(), h)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if starts.Load() != 2 {
		t.Fatal("did not reconstruct after network change")
	}
}
