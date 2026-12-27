//go:build octact_easytier

package transport

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	et "github.com/easytier/easytier/easytier-go"
	"github.com/easytier/easytier/easytier-go/platform"
	"github.com/easytier/easytier/easytier-go/platform/netstd"
	p "octact/core/internal/protocol"
)

const coreHash = "23184c6e2619e1848e5d682d055911f4625eae77cc35020fcc83df1a4dd792ba"

type overlayListener struct {
	net.Listener
}

func (l overlayListener) Accept() (net.Conn, error) {
	c, e := l.Listener.Accept()
	if e != nil {
		return nil, e
	}
	return &overlayConn{Conn: c}, nil
}

type dialTrace struct {
	linkTrace
	dial, tries atomic.Int64
}

type network struct {
	host           *et.Host
	node           *et.Instance
	server         bool
	stats          OverlayStats
	events         *events
	pair, business dialTrace
	first          atomic.Bool
}

const serverIP uint32 = 0x0a4f4301
const clientIP uint32 = 0x0a4f4302

func validRoute(r *et.Route) bool {
	return r != nil && r.PeerId != 0 && r.NextHopPeerId != 0 && ((r.Cost == 1 && r.PeerId == r.NextHopPeerId) || (r.Cost > 1 && r.PeerId != r.NextHopPeerId))
}
func routePath(cost int32, next, udp bool) string {
	switch {
	case cost > 1 && !next:
		return "relay"
	case cost == 1 && next && udp:
		return "udp"
	default:
		return "unknown"
	}
}
func (n *network) Diagnostics(ctx context.Context) OverlayStats {
	s := n.stats
	s.Path = "unknown"
	s.PairDial, s.PairTries, s.PairTLS = n.pair.dial.Load(), n.pair.tries.Load(), n.pair.tls.Load()
	s.PairFrame, s.PairReply, s.PairEOF = n.pair.frame.Load(), n.pair.reply.Load(), n.pair.eof.Load()
	s.BusinessDial, s.BusinessTries, s.BusinessTLS, s.Hello = n.business.dial.Load(), n.business.tries.Load(), n.business.tls.Load(), n.business.hello.Load()
	s.STUNRequests, s.STUNResponses, s.STUNExpired = n.events.stun.counts(time.Now())
	s.Controls, s.Direct = n.events.controls.Load(), n.events.direct.Load()
	s.PunchWrites, s.Blocked = n.events.punch.Load(), n.events.blocked.Load()
	s.Warm = warmMS.Load()
	s.Bootstrap = n.events.bootstrap.Load()
	s.STUNDNS = n.events.queries.Load()
	s.STUNAnswers = n.events.answers.Load()
	s.Candidates = n.events.candidates.Load()
	want := serverIP
	if n.server {
		want = clientIP
	}
	routes, err := n.node.ListRoute(ctx)
	if err != nil {
		return s
	}
	for _, r := range routes {
		if !validRoute(r) || r.GetIpv4Addr().GetAddress().GetAddr() != want {
			continue
		}
		direct := r.PeerId == r.NextHopPeerId
		udp := false
		if direct {
			peers, e := n.node.ListPeer(ctx)
			if e != nil {
				return s
			}
			for _, peer := range peers {
				if peer.PeerId == r.PeerId {
					for _, c := range peer.Conns {
						if !c.IsClosed && c.GetTunnel().GetTunnelType() == "udp" {
							udp = true
						}
					}
				}
			}
		}
		s.Path = routePath(int32(r.Cost), direct, udp)
		if info, e := n.node.ShowNodeInfo(ctx); e == nil && info.GetStunInfo().GetUdpNatType() != 0 {
			s.NATKnown = 1
		}
		break
	}
	return s
}

func (n *network) PeerVisible(ctx context.Context) bool {
	want := serverIP
	if n.server {
		want = clientIP
	}
	routes, e := n.node.ListRoute(ctx)
	if e != nil {
		return false
	}
	for _, r := range routes {
		if validRoute(r) && r.GetIpv4Addr().GetAddress().GetAddr() == want {
			return true
		}
	}
	return false
}

func (n *network) Close() { _ = n.host.Close(context.Background()) }
func (n *network) Listen() (net.Listener, error) {
	if !n.server {
		return nil, OverlayUnreachable
	}
	l, e := n.node.Listen("tcp4", ":7680")
	if e != nil {
		return nil, OverlayUnreachable
	}
	return overlayListener{l}, nil
}
func (n *network) DialPair(ctx context.Context) (net.Conn, error) {
	return n.dial(ctx, &n.pair)
}
func (n *network) Dial(ctx context.Context) (net.Conn, error) {
	if n.first.CompareAndSwap(false, true) {
		return n.dial(ctx, &n.business)
	}
	return n.dial(ctx, nil)
}
func (n *network) dial(ctx context.Context, trace *dialTrace) (net.Conn, error) {
	start := time.Now()
	if trace != nil {
		defer func() { trace.dial.Add(elapsed(start)) }()
	}
	if n.server {
		return nil, OverlayUnreachable
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for attempt := range maxPairDials {
		if ctx.Err() != nil {
			return nil, OverlayUnreachable
		}
		if t := pairProgress(ctx); attempt > 0 && t != nil {
			if t.dials >= maxPairDials {
				return nil, OverlayUnreachable
			}
			t.dials++
		}
		if trace != nil {
			trace.tries.Add(1)
		}
		trial, end := context.WithTimeout(ctx, 2500*time.Millisecond)
		c, e := n.node.Dial(trial, "tcp4", OverlayAddress)
		end()
		if e == nil {
			conn := &overlayConn{Conn: c}
			if trace != nil {
				conn.trace = &trace.linkTrace
			}
			return conn, nil
		}
		select {
		case <-ctx.Done():
			return nil, OverlayUnreachable
		case <-time.After(200 * time.Millisecond):
		}
	}
	return nil, OverlayUnreachable
}

// Socket permissions are enforced outside the guest too. In particular a
// remote packet addressed to the virtual IP cannot open a host proxy socket.
type events struct {
	stun                                    bindingStats
	controls, direct, punch, blocked        atomic.Int64
	queries, answers, candidates, bootstrap atomic.Int64
	started                                 time.Time
}

type dns struct{ events *events }

func (d dns) LookupIP(ctx context.Context, q platform.DNSQuery) ([]netip.Addr, error) {
	if q.Host != "stun.miwifi.com" && q.Host != "stun.cloudflare.com" {
		return nil, net.ErrClosed
	}
	d.events.queries.Add(1)
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	list, err := (netstd.DNSResolver{}).LookupIP(ctx, q)
	list = slices.DeleteFunc(list, func(ip netip.Addr) bool { return !publicUnderlay(ip.Unmap()) })
	if len(list) > 0 {
		d.events.answers.Add(1)
	}
	return list, err
}
func (dns) LookupTXT(context.Context, platform.DNSQuery) (string, error) { return "", net.ErrClosed }
func (dns) LookupSRV(context.Context, platform.DNSQuery) ([]*net.SRV, error) {
	return nil, net.ErrClosed
}

type sockets struct{ bootstrap []netip.Addr }

func (s sockets) ConnectTCP(ctx context.Context, o platform.TCPConnectOptions) (net.Conn, error) {
	if o.RemoteAddr == nil || o.Purpose != platform.TCPConnectManual && o.Purpose != platform.TCPConnectDirect || o.RemoteAddr.Port != 11010 || !slices.Contains(s.bootstrap, o.RemoteAddr.AddrPort().Addr().Unmap()) {
		return nil, net.ErrClosed
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	return (netstd.SocketFactory{}).ConnectTCP(ctx, o)
}
func (sockets) ListenTCP(ctx context.Context, o platform.TCPListenOptions) (net.Listener, error) {
	// EasyTier leases a source port for each outbound virtual TCP stream.
	// Only reserve an ephemeral loopback port, never the requested wildcard.
	if o.Purpose != platform.TCPListenPortLease || o.Bind.LocalAddr == nil || o.Bind.LocalAddr.Port != 0 {
		return nil, net.ErrClosed
	}
	return (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
}
func (sockets) BindUDP(ctx context.Context, o platform.UDPBindOptions) (net.PacketConn, error) {
	switch o.Purpose {
	case platform.UDPBindHolePunchCandidate, platform.UDPBindHolePunchControl, platform.UDPBindSTUNProbe, platform.UDPBindDirect:
	default:
		return nil, net.ErrClosed
	}
	c, e := (netstd.SocketFactory{}).BindUDP(ctx, o)
	if e != nil {
		return nil, e
	}
	return publicUDP{c}, nil
}

type publicUDP struct{ net.PacketConn }

func (publicUDPConn publicUDP) WriteTo(b []byte, addr net.Addr) (int, error) {
	u, ok := addr.(*net.UDPAddr)
	if !ok || !publicUnderlay(u.AddrPort().Addr().Unmap()) {
		return 0, net.ErrClosed
	}
	return publicUDPConn.PacketConn.WriteTo(b, addr)
}
func publicUnderlay(ip netip.Addr) bool {
	return ip.Is4() && ip.IsGlobalUnicast() && !ip.IsPrivate() && !netip.MustParsePrefix("100.64.0.0/10").Contains(ip) && ip.As4()[0] != 0
}

// Compile the embedded module during native review. No instance, peer,
// DNS lookup or network socket exists until OpenOverlay after consent.
var warm sync.Once
var warmMS atomic.Int64

func WarmOverlay() {
	warm.Do(func() {
		start := time.Now()
		if et.CoreInfo().SHA256 != coreHash {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
		defer cancel()
		if h, err := et.New(ctx, et.Options{}); err == nil {
			warmMS.Store(time.Since(start).Milliseconds())
			_ = h.Close(context.Background())
		}
	})
}

type trackedSockets struct {
	sockets
	events *events
}

func (s trackedSockets) ConnectTCP(ctx context.Context, o platform.TCPConnectOptions) (net.Conn, error) {
	c, e := s.sockets.ConnectTCP(ctx, o)
	if e == nil {
		s.events.bootstrap.CompareAndSwap(0, max(int64(1), time.Since(s.events.started).Milliseconds()))
	}
	return c, e
}
func (s trackedSockets) BindUDP(ctx context.Context, o platform.UDPBindOptions) (net.PacketConn, error) {
	c, e := s.sockets.BindUDP(ctx, o)
	if e != nil {
		return nil, e
	}
	switch o.Purpose {
	case platform.UDPBindHolePunchCandidate:
		s.events.candidates.Add(1)
	case platform.UDPBindHolePunchControl:
		s.events.controls.Add(1)
	case platform.UDPBindDirect:
		s.events.direct.Add(1)
	}
	return &observedUDP{c, s.events, o.Purpose}, nil
}

func OpenOverlay(ctx context.Context, seed [32]byte, server bool) (Overlay, error) {
	if et.CoreInfo().SHA256 != coreHash {
		return nil, p.Code("ERR_HASH_MISMATCH")
	}
	ctx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	start := time.Now()
	peers := resolvePeers(ctx, net.DefaultResolver.LookupNetIP)
	if len(peers) == 0 {
		return nil, OverlayUnreachable
	}
	return launchOverlay(ctx, seed, server, peers, time.Since(start).Milliseconds())
}

func resolvePeers(ctx context.Context, lookup func(context.Context, string, string) ([]netip.Addr, error)) []netip.Addr {
	hosts := []string{"225284.xyz", "dreamlife.indevs.in"}
	found := make([]netip.Addr, len(hosts))
	var wg sync.WaitGroup
	for i, host := range hosts {
		wg.Go(func() {
			for attempt := 0; attempt < 2 && ctx.Err() == nil; attempt++ {
				trial, cancel := context.WithTimeout(ctx, time.Second)
				ips, _ := lookup(trial, "ip4", host)
				cancel()
				for _, ip := range ips {
					if publicUnderlay(ip) {
						found[i] = ip
						return
					}
				}
			}
		})
	}
	wg.Wait()
	return slices.Compact(slices.DeleteFunc(found, func(ip netip.Addr) bool { return !ip.IsValid() }))
}

// A newly advertised relay can change before the reverse path converges.
// Confirm its next hop on a second routing update before sending the first
// SYN. A direct route needs no relay confirmation. No additional traffic is
// generated by these local table reads.
type routeSample struct {
	target, next uint32
	seen         bool
}

func (s *routeSample) ready(r *et.Route) bool {
	if !validRoute(r) {
		*s = routeSample{}
		return false
	}
	if r.PeerId == r.NextHopPeerId && r.Cost == 1 {
		return true
	}
	current := routeSample{target: r.PeerId, next: r.NextHopPeerId, seen: true}
	stable := *s == current
	*s = current
	return stable
}

func launchOverlay(ctx context.Context, seed [32]byte, server bool, peers []netip.Addr, dnsMS int64) (Overlay, error) {
	start := time.Now()
	ev := &events{}
	host, e := et.New(ctx, et.Options{Platform: platform.Services{Sockets: trackedSockets{sockets{peers}, ev}, DNS: dns{ev}}})
	if e != nil {
		return nil, p.Code("ERR_UNAVAILABLE")
	}
	n := &network{host: host, server: server, events: ev, stats: OverlayStats{DNS: dnsMS, Load: time.Since(start).Milliseconds(), Resolved: int64(len(peers))}}
	ev.started = time.Now()
	ready := false
	defer func() {
		if !ready {
			n.Close()
		}
	}()
	role := 2
	if server {
		role = 1
	}
	stun := ""
	if len(peers) > 0 {
		stun = `"stun.miwifi.com:3478","stun.cloudflare.com:3478"`
	}
	name := sha256.Sum256(seed[:])
	config := fmt.Sprintf(`hostname="octact"
ipv4="10.79.67.%d/24"
listeners=[]
stun_servers=[%s]
stun_servers_v6=[]
tcp_stun_servers=[]
[network_identity]
network_name="oct-%x"
network_secret="%x"
`, role, stun, name[:16], seed)
	for _, ip := range peers {
		config += fmt.Sprintf("[[peer]]\nuri=\"tcp://%s:11010\"\n", ip)
	}
	config += `[flags]
enable_encryption=true
relay_network_whitelist=""
relay_all_peer_rpc=false
disable_relay_data=true
disable_tcp_hole_punching=true
disable_sym_hole_punching=true
disable_kcp_input=true
disable_quic_input=true
enable_exit_node=false
accept_dns=false
[secure_mode]
enabled=true
`
	n.node, e = host.CreateInstanceTOML(ctx, "octact", "", config)
	if e != nil || n.node.Start(ctx) != nil {
		return nil, p.Code("ERR_UNAVAILABLE")
	}
	n.stats.Start = time.Since(ev.started).Milliseconds()
	var sample routeSample
	interval := 100 * time.Millisecond
	if !server {
		interval = 150 * time.Millisecond
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, OverlayUnreachable
		case <-tick.C:
			routes, e := n.node.ListRoute(ctx)
			var route *et.Route
			if e == nil {
				for _, r := range routes {
					if validRoute(r) && (server && r.Ipv4Addr == nil || !server && r.GetIpv4Addr().GetAddress().GetAddr() == serverIP) {
						route = r
						break
					}
				}
			}
			if (server && route != nil) || (!server && sample.ready(route)) {
				n.stats.Ready = time.Since(ev.started).Milliseconds()
				ready = true
				return n, nil
			}
		}
	}
}
