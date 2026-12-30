// Package transport provides multi-host LAN direct and embedded EasyTier WASM
// cross-network connectivity. No TUN device or elevated privilege is required.
package transport

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	et "github.com/easytier/easytier/easytier-go"
	"github.com/easytier/easytier/easytier-go/platform"
	"github.com/easytier/easytier/easytier-go/platform/netstd"

	"octact/core/internal/config"
	p "octact/core/internal/protocol"
	"octact/core/internal/statusdiag"
	"octact/core/ports"
)

const (
	coreHash           = "23184c6e2619e1848e5d682d055911f4625eae77cc35020fcc83df1a4dd792ba"
	VirtualPort        = 7680
	LANDialTimeout     = 1500 * time.Millisecond
	StatusProbeTimeout = 5 * time.Second
	meshDialTimeout    = 8 * time.Second
	routeWait          = 1500 * time.Millisecond
	routePoll          = 150 * time.Millisecond
	relayJoinWindow    = 4 * routePoll
)

type MeshConfig struct {
	Hostname   string
	MeshName   string
	MeshSecret string
	IPv4       string
	RelayPeers []string
}

type resolvedPeer struct {
	Scheme   string
	Hostname string
	IP       netip.Addr
	Port     uint16
}

func (r resolvedPeer) URI() string {
	return fmt.Sprintf("%s://%s:%d", r.Scheme, r.IP.String(), r.Port)
}

type meshDNS struct{ network ports.Network }

func (d meshDNS) LookupIP(ctx context.Context, q platform.DNSQuery) ([]netip.Addr, error) {
	if q.Host != "stun.miwifi.com" && q.Host != "stun.cloudflare.com" {
		return nil, net.ErrClosed
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	if d.network != nil && q.IPVersion != 6 {
		if ips, e := ResolvePublic(ctx, d.network, q.Host, false); e == nil {
			return ips, nil
		}
	}
	list, err := (netstd.DNSResolver{}).LookupIP(ctx, q)
	list = slices.DeleteFunc(list, func(ip netip.Addr) bool { return !publicUnderlay(ip.Unmap()) })
	return list, err
}

func (meshDNS) LookupTXT(context.Context, platform.DNSQuery) (string, error) {
	return "", net.ErrClosed
}

func (meshDNS) LookupSRV(context.Context, platform.DNSQuery) ([]*net.SRV, error) {
	return nil, net.ErrClosed
}

type meshSockets struct {
	network ports.Network
	allowed []resolvedPeer
	lookup  func(context.Context, string, string) ([]netip.Addr, error)
}

func (s meshSockets) ConnectTCP(ctx context.Context, o platform.TCPConnectOptions) (net.Conn, error) {
	if o.RemoteAddr == nil || (o.Purpose != platform.TCPConnectManual && o.Purpose != platform.TCPConnectDirect) {
		return nil, net.ErrClosed
	}
	ap := o.RemoteAddr.AddrPort()
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	system := func(ctx context.Context) (net.Conn, error) {
		dest, err := s.relayTarget(ctx, ap.Addr().Unmap(), ap.Port())
		if err != nil {
			return nil, err
		}
		o.RemoteAddr = net.TCPAddrFromAddrPort(dest)
		return (netstd.SocketFactory{}).ConnectTCP(ctx, o)
	}
	if s.network != nil && o.Bind.Context.SocketMark == nil && o.Bind.Context.NetNS == nil && o.Bind.BindDevice == nil && (o.Bind.LocalAddr == nil || o.Bind.LocalAddr.Port == 0 && o.Bind.LocalAddr.IP.IsUnspecified()) {
		for _, peer := range s.allowed {
			if peer.IP == ap.Addr().Unmap() && peer.Port == ap.Port() && trustedPublic(peer.Hostname) && peer.Scheme == "tcp" {
				return raceTCP(ctx, func(ctx context.Context) (net.Conn, error) {
					ips, err := ResolvePublic(ctx, s.network, peer.Hostname, false)
					if err != nil {
						return nil, err
					}
					for _, ip := range ips {
						var c net.Conn
						c, err = s.network.DialPhysical(ctx, netip.AddrPortFrom(ip, peer.Port))
						if err == nil {
							return c, nil
						}
					}
					return nil, err
				}, system)
			}
		}
	}
	return system(ctx)
}

// The WASM retains the boot-time IP. A new TCP socket must follow the
// system mapping of that configured relay name, even without a NIC event.
func (s meshSockets) relayTarget(ctx context.Context, addr netip.Addr, port uint16) (netip.AddrPort, error) {
	for _, peer := range s.allowed {
		if peer.IP != addr || peer.Port != port {
			continue
		}
		if peer.Hostname == "" {
			return netip.AddrPortFrom(addr, port), nil
		}
		lookup := s.lookup
		if lookup == nil {
			lookup = net.DefaultResolver.LookupNetIP
		}
		ips, err := lookup(ctx, "ip4", peer.Hostname)
		if err != nil {
			return netip.AddrPort{}, net.ErrClosed
		}
		for _, ip := range ips {
			if ip.Unmap() == addr {
				return netip.AddrPortFrom(addr, port), nil
			}
		}
		for _, ip := range ips {
			ip = ip.Unmap()
			if ip.Is4() {
				return netip.AddrPortFrom(ip, port), nil
			}
		}
		return netip.AddrPort{}, net.ErrClosed
	}
	return netip.AddrPort{}, net.ErrClosed
}

func (meshSockets) ListenTCP(ctx context.Context, o platform.TCPListenOptions) (net.Listener, error) {
	if o.Purpose != platform.TCPListenPortLease || o.Bind.LocalAddr == nil || o.Bind.LocalAddr.Port != 0 {
		return nil, net.ErrClosed
	}
	return (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
}

func (s meshSockets) BindUDP(ctx context.Context, o platform.UDPBindOptions) (net.PacketConn, error) {
	switch o.Purpose {
	case platform.UDPBindHolePunchCandidate, platform.UDPBindHolePunchControl, platform.UDPBindSTUNProbe, platform.UDPBindDirect:
	default:
		return nil, net.ErrClosed
	}
	if s.network != nil && o.Context.SocketMark == nil && o.Context.NetNS == nil && o.BindDevice == nil && !o.ReuseAddr && !o.ReusePort && !o.OnlyV6 && o.Context.IPVersion != 6 && (o.LocalAddr == nil || o.LocalAddr.IP.IsUnspecified()) {
		var port uint16
		if o.LocalAddr != nil {
			port = uint16(o.LocalAddr.Port)
		}
		if c, err := s.network.ListenPhysical(ctx, netip.MustParseAddr("223.5.5.5"), port); err == nil {
			return publicUDP{c}, nil
		}
	}
	c, e := (netstd.SocketFactory{}).BindUDP(ctx, o)
	if e != nil {
		return nil, e
	}
	return publicUDP{c}, nil
}

type publicUDP struct{ net.PacketConn }

func (u publicUDP) WriteTo(b []byte, addr net.Addr) (int, error) {
	ua, ok := addr.(*net.UDPAddr)
	if !ok || !publicUnderlay(ua.AddrPort().Addr().Unmap()) {
		return 0, net.ErrClosed
	}
	return u.PacketConn.WriteTo(b, addr)
}

func publicUnderlay(ip netip.Addr) bool {
	return ip.Is4() && publicAddress(ip)
}

func resolveRelayPeers(ctx context.Context, raw []string, lookup func(context.Context, string, string) ([]netip.Addr, error)) []resolvedPeer {
	if len(raw) == 0 {
		raw = config.DefaultRelayPeers
	}
	found := make([]resolvedPeer, len(raw))
	var wg sync.WaitGroup
	for i, peer := range raw {
		u, err := url.Parse(peer)
		if err != nil || u.Host == "" {
			continue
		}
		host, portStr, err := net.SplitHostPort(u.Host)
		if err != nil {
			continue
		}
		port, err := strconv.ParseUint(portStr, 10, 16)
		if err != nil || port == 0 {
			continue
		}
		scheme := u.Scheme
		if scheme == "" {
			scheme = "tcp"
		}
		if ip, err := netip.ParseAddr(host); err == nil {
			ip = ip.Unmap()
			if ip.Is4() {
				found[i] = resolvedPeer{Scheme: scheme, IP: ip, Port: uint16(port)}
			}
			continue
		}
		wg.Go(func() {
			for attempt := 0; attempt < 2 && ctx.Err() == nil; attempt++ {
				trial, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
				ips, _ := lookup(trial, "ip4", host)
				cancel()
				for _, ip := range ips {
					ip = ip.Unmap()
					if ip.Is4() {
						found[i] = resolvedPeer{Scheme: scheme, Hostname: host, IP: ip, Port: uint16(port)}
						return
					}
				}
			}
		})
	}
	wg.Wait()
	return slices.DeleteFunc(found, func(r resolvedPeer) bool { return !r.IP.IsValid() })
}

func buildMeshTOML(cfg MeshConfig, peers []resolvedPeer) string {
	hostname := cfg.Hostname
	if hostname == "" {
		hostname = "octact"
	}
	stun := ""
	if len(peers) > 0 {
		stun = `"stun.miwifi.com:3478","stun.cloudflare.com:3478"`
	}
	var b strings.Builder
	fmt.Fprintf(&b, "hostname=%q\n", hostname)
	fmt.Fprintf(&b, "ipv4=%q\n", cfg.IPv4+"/24")
	b.WriteString("listeners=[]\n")
	fmt.Fprintf(&b, "stun_servers=[%s]\n", stun)
	b.WriteString("stun_servers_v6=[]\n")
	b.WriteString("tcp_stun_servers=[]\n")
	b.WriteString("[network_identity]\n")
	fmt.Fprintf(&b, "network_name=%q\n", cfg.MeshName)
	fmt.Fprintf(&b, "network_secret=%q\n", cfg.MeshSecret)
	for _, peer := range peers {
		fmt.Fprintf(&b, "[[peer]]\nuri=%q\n", peer.URI())
	}
	b.WriteString(`[flags]
enable_encryption=true
relay_network_whitelist=""
relay_all_peer_rpc=false
disable_relay_data=false
disable_tcp_hole_punching=true
disable_sym_hole_punching=true
disable_kcp_input=true
disable_quic_input=true
enable_exit_node=false
accept_dns=false
[secure_mode]
enabled=true
`)
	return b.String()
}

type meshNode interface {
	Listen(string, string) (net.Listener, error)
	Dial(context.Context, string, string) (net.Conn, error)
	ListRoute(context.Context) ([]*et.Route, error)
	ListPeer(context.Context) ([]*et.PeerInfo, error)
}

// Mesh wraps a live embedded EasyTier WASM instance capable of both listening
// for inbound virtual connections and dialing any peer IPv4 on the same mesh.
type Mesh struct {
	traceID       int64
	cfg           MeshConfig
	host          *et.Host
	node          meshNode
	once          sync.Once
	dialFn        func(ctx context.Context, targetIP string, port int) (net.Conn, error)
	closeFn       func() error
	opened        time.Time
	health        map[string]relaySample
	inboundRoutes map[uint32]string
	routesUntil   time.Time
	clientConns   int // active connections, protected by MeshSupervisor.mu
}

func OpenMesh(ctx context.Context, cfg MeshConfig) (*Mesh, error) { return openMesh(ctx, cfg, nil) }

func openMesh(ctx context.Context, cfg MeshConfig, network ports.Network) (*Mesh, error) {
	if et.CoreInfo().SHA256 != coreHash {
		return nil, p.Code("ERR_HASH_MISMATCH")
	}
	if !config.Label(cfg.MeshName) || !config.Label(cfg.MeshSecret) {
		return nil, p.ErrParams
	}
	if ip, err := netip.ParseAddr(cfg.IPv4); err != nil || !ip.Is4() || !ip.IsPrivate() {
		return nil, p.ErrParams
	}
	openCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	peers := resolveRelayPeers(openCtx, cfg.RelayPeers, func(ctx context.Context, family, host string) ([]netip.Addr, error) {
		if network != nil && trustedPublic(host) {
			trial, stop := context.WithTimeout(ctx, 800*time.Millisecond)
			defer stop()
			if ips, e := ResolvePublic(trial, network, host, false); e == nil {
				return ips, nil
			}
		}
		return net.DefaultResolver.LookupNetIP(ctx, family, host)
	})
	if len(peers) == 0 {
		return nil, p.ErrUnreachable
	}
	sockets := meshSockets{allowed: peers, network: network}
	host, err := et.New(openCtx, et.Options{
		Platform: platform.Services{
			Sockets:     sockets,
			Environment: sockets,
			DNS:         meshDNS{network},
		},
	})
	if err != nil {
		return nil, p.ErrUnavailable
	}
	m := &Mesh{cfg: cfg, host: host}
	if statusdiag.Enabled() {
		m.traceID = statusdiag.Next()
	}
	ready := false
	defer func() {
		if !ready {
			_ = m.Close()
		}
	}()
	tomlCfg := buildMeshTOML(cfg, peers)
	inst, err := host.CreateInstanceTOML(openCtx, "octact", "", tomlCfg)
	if err != nil {
		return nil, p.ErrUnavailable
	}
	if err := inst.Start(openCtx); err != nil {
		return nil, p.ErrUnavailable
	}
	m.node = inst
	m.opened = time.Now()
	ready = true
	return m, nil
}

func (m *Mesh) Listen(port int) (net.Listener, error) {
	if port <= 0 {
		port = VirtualPort
	}
	return m.node.Listen("tcp4", ":"+strconv.Itoa(port))
}

func (m *Mesh) warming() bool { return !m.opened.IsZero() && time.Since(m.opened) < 45*time.Second }

func awaitTarget(ctx context.Context, ip string, list func(context.Context) ([]*et.Route, error)) bool {
	return observeTarget(ctx, ip, list, time.Time{})
}

// Immediately after joining, a forward route through a relay can appear
// before the peer has our return route. Sending then can strand the first
// secure handshake until its own timeout. Only a named cold probe samples
// through this brief convergence window, charged to the original route
// budget. A direct route can be used immediately. No snapshot proves liveness.
func observeTarget(ctx context.Context, ip string, list func(context.Context) ([]*et.Route, error), opened time.Time) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil || !a.Is4() {
		return false
	}
	v := a.As4()
	want := binary.BigEndian.Uint32(v[:])
	ticker := time.NewTicker(routePoll)
	defer ticker.Stop()
	t := statusdiag.From(ctx)
	var seen bool
	for {
		t.Mark("list")
		routes, err := list(ctx)
		t.Result("listed", err)
		if err != nil {
			return seen
		}
		for _, route := range routes {
			if route.GetIpv4Addr().GetAddress().GetAddr() != want {
				continue
			}
			if !seen {
				t.Value("route_seen", int64(route.GetCost()))
			}
			seen = true
			if route.GetCost() <= 1 || opened.IsZero() {
				return true
			}
			if until, ok := ctx.Deadline(); ok && time.Until(until) < routePoll {
				return true
			}
			break
		}
		if seen && time.Since(opened) >= relayJoinWindow {
			return true
		}
		select {
		case <-ctx.Done():
			return seen
		case <-ticker.C:
		}
	}
}

// A named status probe may wait for the initial foreign client and its
// target route. Neither a route nor a failed route lookup decides liveness.
// Existing primary listeners are managed independently by runPrimary.
func (s *MeshSupervisor) prepareStatus(ctx context.Context, h config.Host) (bool, error) {
	if s == nil || ctx.Err() != nil {
		return false, p.ErrUnreachable
	}
	s.mu.Lock()
	primary := s.cfg.MeshName == h.MeshName && s.cfg.MeshSecret == h.MeshSecret
	s.mu.Unlock()
	if primary {
		return false, nil
	}
	t := statusdiag.From(ctx)
	start := time.Now()
	t.At("open", start, 0)
	m, err := s.getOrOpenClientMesh(ctx, h, h.MeshName+"\x00"+h.MeshSecret, nil)
	opened := time.Now()
	if err == nil {
		t.At("opened", opened, m.traceID)
	} else {
		t.Mark("open_error")
	}
	seen := false
	cold := err == nil && m.warming()
	if cold && m.node != nil {
		// The snapshot is advisory. Do not spend the rest of a slow join
		// polling it before the first real virtual connection attempt.
		window := routeWait
		if until, ok := ctx.Deadline(); ok {
			window = min(window, time.Until(until)-StatusProbeTimeout)
		}
		if window > 0 {
			wait, stop := context.WithTimeout(ctx, window)
			seen = observeTarget(wait, h.MeshIP, m.node.ListRoute, m.opened)
			stop()
		}
	}
	if statusdiag.Enabled() {
		end := time.Now()
		t.At("route_done", end, 0)
		statusdiag.Prepared(opened.Sub(start), err == nil, end.Sub(opened), seen)
	}
	return cold, err
}

type preparedStatusKey struct{}

// WithPreparedStatus carries the absolute cutoff through net/http, which
// detaches dial contexts from request deadlines but preserves their values.
// Only the cold status request has already observed the target route.
func WithPreparedStatus(ctx context.Context) context.Context {
	until, ok := ctx.Deadline()
	if !ok {
		return ctx
	}
	return context.WithValue(ctx, preparedStatusKey{}, until)
}

// Prime opens the foreign client without sending any peer request. Concurrent
// dials share its existing singleflight, even if the first caller times out.
func (s *MeshSupervisor) Prime(ctx context.Context, h config.Host) {
	if h.MeshName == "" || h.MeshSecret == "" || h.MeshIP == "" {
		return
	}
	ctx, t := statusdiag.Begin(ctx, "prime")
	defer t.Mark("prime_done")
	key := h.MeshName + "\x00" + h.MeshSecret
	s.mu.Lock()
	skip := !s.enabled || s.runCtx == nil || s.cfg.MeshName == h.MeshName && s.cfg.MeshSecret == h.MeshSecret || s.clients[key] != nil
	s.mu.Unlock()
	if !skip {
		_, _ = s.getOrOpenClientMesh(ctx, h, key, nil)
	}
}

func (m *Mesh) Dial(ctx context.Context, targetIP string, port int) (net.Conn, error) {
	if port <= 0 {
		port = VirtualPort
	}
	if m.dialFn != nil {
		return m.dialFn(ctx, targetIP, port)
	}
	t := statusdiag.From(ctx)
	t.Value("instance", m.traceID)
	addr := net.JoinHostPort(targetIP, strconv.Itoa(port))
	until, prepared := ctx.Value(preparedStatusKey{}).(time.Time)
	if !prepared {
		until = time.Now().Add(meshDialTimeout)
	}
	dialCtx, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	if !prepared && m.warming() {
		// Wait briefly for the target route. An absent or old management
		// snapshot is not a hard veto on the actual virtual dial.
		wait, stop := context.WithTimeout(dialCtx, routeWait)
		if awaitTarget(wait, targetIP, m.node.ListRoute) {
			t.Mark("seen")
		} else {
			t.Mark("unseen")
		}
		stop()
	}
	for {
		if dialCtx.Err() != nil {
			return nil, p.ErrUnreachable
		}
		t.Remaining("budget", dialCtx)
		trial, end := context.WithTimeout(dialCtx, 2500*time.Millisecond)
		var stopWatch func() bool
		if t != nil {
			stopWatch = context.AfterFunc(trial, func() { t.Result("trial_cancel", trial.Err()) })
			t.Remaining("tcp", trial)
		}
		c, err := m.node.Dial(trial, "tcp4", addr)
		t.Result("tcp_return", err)
		if t != nil {
			stopWatch()
			if cause := trial.Err(); cause != nil {
				t.Result("trial_end", cause)
			}
		}
		end()
		if err == nil {
			return c, nil
		}
		t.Mark("backoff")
		select {
		case <-dialCtx.Done():
			t.Mark("interrupted")
			return nil, p.ErrUnreachable
		case <-time.After(300 * time.Millisecond):
			t.Mark("retry")
		}
	}

}

func (m *Mesh) Close() error {
	var err error
	m.once.Do(func() {
		if m.closeFn != nil {
			err = m.closeFn()
			return
		}
		if m.host != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			defer cancel()
			err = m.host.Close(ctx)
		}
	})
	return err
}

type meshOpenCall struct {
	done chan struct{}
	mesh *Mesh
	err  error
}

// MeshSupervisor runs the node's primary EasyTier mesh asynchronously in the
// background without ever blocking LAN listener startup, and caches on-demand
// client meshes for foreign single-host connection codes.
type MeshSupervisor struct {
	mu           sync.Mutex
	parent       context.Context
	runCtx       context.Context
	cancel       context.CancelFunc
	done         chan struct{}
	wg           sync.WaitGroup
	gen          uint64
	enabled      bool
	cfg          MeshConfig
	localID      string
	onAccept     func(net.Conn)
	primary      *Mesh
	primaryReady chan struct{}
	refreshAfter time.Time
	connected    atomic.Bool
	clients      map[string]*Mesh         // key: meshName + "\x00" + meshSecret
	opening      map[string]*meshOpenCall // singleflight in-flight client mesh opens

	// Injectable hooks for unit tests.
	openFn func(context.Context, MeshConfig) (*Mesh, error)
}

func NewMeshSupervisor(parent context.Context, localID string, onAccept func(net.Conn), native ...ports.Network) *MeshSupervisor {
	var network ports.Network
	if len(native) > 0 {
		network = native[0]
	}
	return &MeshSupervisor{
		parent:   parent,
		localID:  localID,
		onAccept: onAccept,
		clients:  make(map[string]*Mesh),
		opening:  make(map[string]*meshOpenCall),
		openFn:   func(ctx context.Context, cfg MeshConfig) (*Mesh, error) { return openMesh(ctx, cfg, network) },
	}
}

func (s *MeshSupervisor) Connected() bool { return s.connected.Load() }

func (s *MeshSupervisor) Enabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enabled
}

// StartClient enables only outgoing connections for standalone stdio.
func (s *MeshSupervisor) StartClient(cfg MeshConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
	s.enabled = true
	s.cfg = cfg
	s.runCtx, s.cancel = context.WithCancel(s.parent)
}

// Retire only unused instances. Re-opening uses the original relay names
// through the system resolver. An empty host denotes an interface change.
func (s *MeshSupervisor) RefreshIdle(h config.Host) {
	s.mu.Lock()
	now := time.Now()
	if !s.enabled || s.runCtx == nil || now.Before(s.refreshAfter) {
		s.mu.Unlock()
		return
	}
	var retire []*Mesh
	if m := s.primary; m != nil && m.clientConns == 0 && (h.NodeID == "" || s.cfg.MeshName == h.MeshName && s.cfg.MeshSecret == h.MeshSecret) {
		s.primary = nil
		s.primaryReady = make(chan struct{})
		retire = append(retire, m)
	}
	for k, m := range s.clients {
		if m.clientConns == 0 && (h.NodeID == "" || k == h.MeshName+"\x00"+h.MeshSecret) {
			delete(s.clients, k)
			retire = append(retire, m)
		}
	}
	if len(retire) > 0 {
		s.refreshAfter = now.Add(5 * time.Second)
	}
	s.mu.Unlock()
	for _, m := range retire {
		_ = m.Close()
	}
}

func (s *MeshSupervisor) Start(enabled bool, cfg MeshConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
	s.enabled = enabled
	s.cfg = cfg
	if !enabled {
		return
	}
	ctx, cancel := context.WithCancel(s.parent)
	done := make(chan struct{})
	s.runCtx = ctx
	s.cancel = cancel
	s.done = done
	s.primaryReady = make(chan struct{})
	go s.runPrimary(ctx, cfg, done)
}

func (s *MeshSupervisor) runPrimary(ctx context.Context, cfg MeshConfig, done chan struct{}) {
	defer close(done)
	defer s.connected.Store(false)
	backoff := 2 * time.Second
	for ctx.Err() == nil {
		m, err := s.openFn(ctx, cfg)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 30*time.Second)
			continue
		}
		ln, err := m.Listen(VirtualPort)
		if err != nil {
			_ = m.Close()
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			continue
		}
		s.mu.Lock()
		s.primary = m
		close(s.primaryReady)
		s.mu.Unlock()
		s.connected.Store(true)
		backoff = 2 * time.Second

		stopWatch := context.AfterFunc(ctx, func() {
			_ = ln.Close()
			_ = m.Close()
		})
		for {
			c, err := ln.Accept()
			var accepted time.Time
			if statusdiag.Enabled() {
				accepted = time.Now()
			}
			if err != nil {
				break
			}
			if s.onAccept != nil {
				s.mu.Lock()
				if s.primary != m {
					s.mu.Unlock()
					_ = c.Close()
					continue
				}
				tracked := s.trackLocked(m, c)
				tracked.accepted = accepted
				s.mu.Unlock()
				s.onAccept(tracked)
			} else {
				_ = c.Close()
			}
		}
		stopWatch()
		s.connected.Store(false)
		s.mu.Lock()
		if s.primary == m {
			s.primary = nil
			s.primaryReady = make(chan struct{})
		}
		s.mu.Unlock()
		_ = ln.Close()
		_ = m.Close()
		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (s *MeshSupervisor) DialMesh(ctx context.Context, h config.Host) (net.Conn, error) {
	if h.MeshName == "" || h.MeshSecret == "" || h.MeshIP == "" {
		return nil, p.ErrUnreachable
	}
	if ctx.Err() != nil {
		return nil, p.ErrCancelled
	}
	s.mu.Lock()
	if !s.enabled || s.runCtx == nil {
		s.mu.Unlock()
		return nil, p.ErrUnreachable
	}
	if s.cfg.MeshName == h.MeshName && s.cfg.MeshSecret == h.MeshSecret {
		// A second instance during startup advertises another route for
		// this node. Wait for the primary within the same dial budget.
		run, ready, m := s.runCtx, s.primaryReady, s.primary
		s.mu.Unlock()
		if m == nil {
			wait, cancel := context.WithTimeout(ctx, meshDialTimeout)
			defer cancel()
			select {
			case <-wait.Done():
				return nil, p.ErrUnreachable
			case <-run.Done():
				return nil, p.ErrCancelled
			case <-ready:
			}
			s.mu.Lock()
			m = s.primary
			s.mu.Unlock()
			if run.Err() != nil || m == nil {
				return nil, p.ErrUnreachable
			}
			ctx = wait
		}
		c, err := m.Dial(ctx, h.MeshIP, VirtualPort)
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		if s.primary != m || run.Err() != nil {
			s.mu.Unlock()
			_ = c.Close()
			return nil, p.ErrCancelled
		}
		tracked := s.trackLocked(m, c)
		tracked.dialID = statusdiag.From(ctx).ID()
		s.mu.Unlock()
		return tracked, nil
	}
	key := h.MeshName + "\x00" + h.MeshSecret
	cached := s.clients[key]
	s.mu.Unlock()

	if cached != nil {
		statusdiag.From(ctx).Value("cached", cached.traceID)
		c, err := s.dialClient(ctx, cached, key, h.MeshIP)
		if err == nil || ctx.Err() != nil || cached.warming() {
			return c, err
		}
	}
	m, err := s.getOrOpenClientMesh(ctx, h, key, cached)
	if err != nil {
		return nil, err
	}
	return s.dialClient(ctx, m, key, h.MeshIP)
}

// IsMesh identifies a connection accepted by the virtual listener.
func IsMesh(c net.Conn) bool { _, ok := c.(*clientConn); return ok }

// MeshTiming identifies a virtual connection without exposing either endpoint.
func MeshTiming(c net.Conn) (time.Time, int64) {
	if v, ok := c.(*clientConn); ok {
		return v.accepted, v.dialID
	}
	return time.Time{}, 0
}

type clientConn struct {
	net.Conn
	accepted time.Time
	dialID   int64
	release  func()
}

func (c *clientConn) Close() error {
	err := c.Conn.Close()
	c.release()
	return err
}

// Count successful dials only. Concurrent failed dials can still share one
// replacement, while an unrelated live connection protects its transport.
func (s *MeshSupervisor) dialClient(ctx context.Context, m *Mesh, key, ip string) (net.Conn, error) {
	c, err := m.Dial(ctx, ip, VirtualPort)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.clients[key] != m || ctx.Err() != nil || s.runCtx == nil {
		s.mu.Unlock()
		_ = c.Close()
		return nil, p.ErrCancelled
	}
	tracked := s.trackLocked(m, c)
	tracked.dialID = statusdiag.From(ctx).ID()
	s.mu.Unlock()
	return tracked, nil
}

func (s *MeshSupervisor) trackLocked(m *Mesh, c net.Conn) *clientConn {
	m.clientConns++
	return &clientConn{Conn: c, release: sync.OnceFunc(func() {
		s.mu.Lock()
		m.clientConns--
		s.mu.Unlock()
	})}
}

func (s *MeshSupervisor) getOrOpenClientMesh(ctx context.Context, h config.Host, key string, stale *Mesh) (*Mesh, error) {
	s.mu.Lock()
	if !s.enabled || s.runCtx == nil || s.parent.Err() != nil {
		s.mu.Unlock()
		return nil, p.ErrUnreachable
	}
	if cur := s.clients[key]; cur != nil && cur != stale {
		s.mu.Unlock()
		statusdiag.From(ctx).Value("reuse", cur.traceID)
		return cur, nil
	}
	if ctx.Err() != nil {
		s.mu.Unlock()
		return nil, p.ErrCancelled
	}
	if stale != nil && stale.clientConns > 0 {
		s.mu.Unlock()
		return nil, p.ErrUnreachable
	}
	t := statusdiag.From(ctx)
	call := s.opening[key]
	if call != nil {
		t.Mark("join")
	}
	if call == nil {
		t.Mark("create")
		call = &meshOpenCall{done: make(chan struct{})}
		s.opening[key] = call
		runCtx := s.runCtx
		startGen := s.gen
		clientCfg := MeshConfig{
			Hostname:   s.cfg.Hostname,
			MeshName:   h.MeshName,
			MeshSecret: h.MeshSecret,
			IPv4:       config.DeterministicMeshIP(s.localID, h.MeshIP),
			RelayPeers: slices.Clone(s.cfg.RelayPeers),
		}
		openFn := s.openFn
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			m, err := openFn(runCtx, clientCfg)
			t.Result("created", err)
			var toClose *Mesh
			s.mu.Lock()
			if err != nil {
				call.err = p.ErrUnreachable
			} else if s.gen != startGen || !s.enabled || s.parent.Err() != nil {
				toClose = m
				call.err = p.ErrCancelled
			} else if existing := s.clients[key]; existing != nil && (existing != stale || existing.clientConns > 0) {
				toClose = m
				call.mesh = existing
			} else {
				if existing != nil {
					toClose = existing
				}
				s.clients[key] = m
				call.mesh = m
			}
			if s.opening[key] == call {
				delete(s.opening, key)
			}
			close(call.done)
			s.mu.Unlock()
			if toClose != nil {
				_ = toClose.Close()
			}
		}()
	}
	s.mu.Unlock()

	select {
	case <-call.done:
		if call.err != nil {
			return nil, call.err
		}
		return call.mesh, nil
	case <-ctx.Done():
		return nil, p.ErrCancelled
	}
}

func (s *MeshSupervisor) stopLocked() {
	s.gen++
	if s.cancel != nil {
		s.cancel()
	}
	done := s.done
	s.cancel = nil
	s.done = nil
	s.runCtx = nil
	s.mu.Unlock()
	if done != nil {
		<-done
	}
	s.wg.Wait()
	s.mu.Lock()
	if s.primary != nil {
		_ = s.primary.Close()
		s.primary = nil
	}
	for k, m := range s.clients {
		_ = m.Close()
		delete(s.clients, k)
	}
	s.connected.Store(false)
}

func (s *MeshSupervisor) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enabled = false
	s.stopLocked()
}

// PeerDialer prefers LAN direct with a 1.5s timeout and falls back seamlessly
// to EasyTier cross-network mesh when LAN fails.
type PeerDialer struct {
	PrepareMesh func(context.Context, config.Host) (bool, error)
	LANTimeout  time.Duration
	LANDial     func(ctx context.Context, addr string) (net.Conn, error)
	MeshDial    func(ctx context.Context, h config.Host) (net.Conn, error)
	MeshEnabled func() bool
}

func DefaultPeerDialer(sup *MeshSupervisor) *PeerDialer {
	return &PeerDialer{
		PrepareMesh: sup.prepareStatus,
		LANTimeout:  LANDialTimeout,
		MeshEnabled: func() bool { return sup != nil && sup.Enabled() },
		LANDial: func(ctx context.Context, addr string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", addr)
		},
		MeshDial: func(ctx context.Context, h config.Host) (net.Conn, error) {
			if sup == nil {
				return nil, p.ErrUnreachable
			}
			return sup.DialMesh(ctx, h)
		},
	}
}

func (d *PeerDialer) Dial(ctx context.Context, h config.Host) (net.Conn, string, error) {
	timeout := d.LANTimeout
	if timeout <= 0 {
		timeout = LANDialTimeout
	}
	if h.LANAddr != "" && d.LANDial != nil {
		lanCtx, cancel := context.WithTimeout(ctx, timeout)
		c, err := d.LANDial(lanCtx, h.LANAddr)
		cancel()
		if err == nil {
			return c, "lan", nil
		}
	}
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	if d.MeshDial != nil && h.MeshName != "" && h.MeshSecret != "" && h.MeshIP != "" {
		c, err := d.MeshDial(ctx, h)
		if err == nil {
			return c, "easytier", nil
		}
	}
	return nil, "", errors.New("ERR_NODE_UNREACHABLE")
}
