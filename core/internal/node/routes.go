package node

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
	"octact/core/internal/statusdiag"
	"octact/core/internal/transport"
)

type peerPath int

const (
	lan peerPath = iota
	mesh
	direct
)

func (p peerPath) String() string {
	if p == direct {
		return "quic"
	}
	if p == mesh {
		return "easytier"
	}
	return "lan"
}

type traffic int

const (
	control traffic = iota
	upload
	download
	statusProbe
	trafficCount
)

// Only real requests update quality. The three classes share connection
// failures, but a successful status must not clear a file stall.
type quality struct {
	completed    bool
	cost, jitter time.Duration
	loss         int // exponentially weighted failures, per mille
	failures     int
	retry        time.Time
}

func (q *quality) fail(now time.Time) {
	q.loss = (3*q.loss + 1000) / 4
	q.failures = min(q.failures+1, 5)
	q.retry = now.Add((1 << q.failures) * time.Second)
}

func (q *quality) success(cost time.Duration) {
	q.completed = true
	if cost > 0 {
		if q.cost == 0 {
			q.cost = cost
		} else {
			q.jitter = (3*q.jitter + (cost - q.cost).Abs()) / 4
			q.cost = (3*q.cost + cost) / 4
		}
	}
	q.loss = 3 * q.loss / 4
	q.failures = 0
	q.retry = time.Time{}
}

type pathState struct {
	connect quality
	usage   [trafficCount]quality
}

type peerClient struct {
	host        config.Host
	engine      *Engine
	pools       [3]*http.Transport
	data        [3]*http.Transport
	dialCtx     context.Context
	retire      context.CancelFunc
	mu          sync.Mutex
	paths       [3]pathState
	session     *directSession
	retryDirect time.Time
	connecting  bool
	blocks      atomic.Bool
	delta       atomic.Bool
	budget      flowBudget
	born        time.Time
	upgrading   chan struct{}

	preferred  [trafficCount]peerPath
	probeAfter time.Time
}

func (pc *peerClient) closeIdle() {
	if pc.retire != nil {
		pc.retire()
	}
	pc.mu.Lock()
	s := pc.session
	pc.mu.Unlock()
	s.retire()
	for _, tr := range pc.data {
		if tr != nil {
			tr.CloseIdleConnections()
		}
	}
	for _, tr := range pc.pools {
		if tr != nil {
			tr.CloseIdleConnections()
		}
	}
}

// Ranking is directional. A past failure can become eligible as a fallback
// after cooldown, but only another success in this class rehabilitates it.
func (p *pathState) score(f traffic) time.Duration {
	q := p.usage[f]
	if q.cost == 0 {
		return 0
	}
	return q.cost + q.jitter + p.connect.cost/8 + p.connect.jitter/4 + time.Duration(q.loss+p.connect.loss)*time.Millisecond
}

const statusProbeInterval = 20 * time.Second

func (pc *peerClient) order(f traffic, now time.Time) []peerPath {
	base := pc.baseOrder(f, now)
	pc.mu.Lock()
	defer pc.mu.Unlock()
	d := pc.session
	q := pc.paths[direct]
	if d == nil || d.conn.Context().Err() != nil || now.Before(q.connect.retry) || now.Before(q.usage[f].retry) {
		return base
	}
	if f == statusProbe || f == control {
		return append([]peerPath{direct}, base...)
	}
	if len(base) > 0 {
		b := pc.paths[base[0]]
		if b.usage[f].completed && q.usage[f].completed && b.score(f) > 0 && b.score(f)*5/4+20*time.Millisecond < q.score(f) {
			return append(base, direct)
		}
	}
	return append([]peerPath{direct}, base...)
}

func (pc *peerClient) baseOrder(f traffic, now time.Time) []peerPath {
	if pc.pools[mesh] == nil && pc.pools[lan] == nil {
		return nil
	}
	// No alternative exists on a single-path pairing.
	if pc.pools[mesh] == nil {
		return []peerPath{lan}
	}
	if pc.pools[lan] == nil {
		return []peerPath{mesh}
	}
	pc.mu.Lock()
	defer pc.mu.Unlock()
	a := pc.preferred[f]
	b := 1 - a
	blocked := func(p peerPath) bool {
		state := &pc.paths[p]
		return now.Before(state.connect.retry) || now.Before(state.usage[f].retry)
	}
	if pc.placeholder() && pc.engine.networkPort() != nil && !pc.paths[lan].connect.completed && pc.paths[lan].connect.failures > 0 {
		// A loopback address on a foreign code cannot establish a cross-host route.
		// Keep it as a fallback for another node running on this same machine.
		return []peerPath{mesh, lan}
	}
	if blocked(a) {
		if blocked(b) {
			// A cooldown is a preference, not an offline verdict. When every
			// route is cooling, admit a real trial instead of returning no path.
			until := func(p peerPath) time.Time {
				s := pc.paths[p]
				retry := s.connect.retry
				if s.usage[f].retry.After(retry) {
					retry = s.usage[f].retry
				}
				return retry
			}
			if until(b).Before(until(a)) {
				a, b = b, a
			}
			if pc.placeholder() {
				a, b = mesh, lan
			}
			return []peerPath{a, b}
		}
		return []peerPath{b}
	}
	if blocked(b) {
		return []peerPath{a}
	}
	healthy := func(p peerPath) bool {
		state := &pc.paths[p]
		return state.connect.failures == 0 && state.usage[f].failures == 0
	}
	// A good but slow route is preferable to an unverified or failing one.
	// Only compare costs when both paths have comparable completed samples.
	ca, cb := pc.paths[a].score(f), pc.paths[b].score(f)
	if healthy(b) && (!healthy(a) || cb > 0 && ca > 0 && cb+cb/4+20*time.Millisecond < ca) {
		a, b = b, a
	}
	if f == statusProbe && !now.Before(pc.probeAfter) {
		// Only an explicitly requested, read-only status may explore. Reserve
		// the budget under the same lock so parallel callers don't all probe.
		if !healthy(b) || pc.paths[a].score(f) > time.Second || b == lan && !pc.paths[b].usage[f].completed {
			pc.probeAfter = now.Add(statusProbeInterval)
			a, b = b, a
		}
	}
	return []peerPath{a, b}
}

func (pc *peerClient) placeholder() bool {
	host, _, _ := net.SplitHostPort(pc.host.LANAddr)
	return net.ParseIP(host).IsLoopback()
}

func (pc *peerClient) coldMesh() bool {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	q := pc.paths[mesh].connect
	return !q.completed && q.failures == 0 && !pc.paths[lan].connect.completed && pc.session == nil
}

func (pc *peerClient) failed(path peerPath, flow traffic, link bool) {
	now := time.Now()
	pc.mu.Lock()
	q := &pc.paths[path].usage[flow]
	if link {
		q = &pc.paths[path].connect
	}
	q.fail(now)
	cold := path == mesh && !pc.paths[mesh].connect.completed && now.Sub(pc.born) < 45*time.Second
	if cold && (link || flow == statusProbe) {
		q.failures = 1
		q.retry = now.Add(250 * time.Millisecond)
	}
	repeated := !cold && q.failures >= 2
	pc.mu.Unlock()
	pc.pools[path].CloseIdleConnections()
	if pc.data[path] != nil && (link || flow == upload || flow == download) {
		pc.data[path].CloseIdleConnections()
	}
	if repeated && path == mesh && pc.engine.mesh != nil {
		pc.engine.mesh.RefreshIdle(pc.host)
	}
}

func (pc *peerClient) success(p peerPath, f traffic, elapsed time.Duration, n int64) {
	if f == upload || f == download {
		// Estimate time for 256 KiB. Tiny archives don't measure throughput.
		if n < 64<<10 {
			elapsed = 0
		} else {
			elapsed = time.Duration(float64(elapsed) * float64(256<<10) / float64(n))
		}
	}
	pc.mu.Lock()
	defer pc.mu.Unlock()
	state := &pc.paths[p]
	state.usage[f].success(elapsed)
	if p == direct {
		return
	}
	other := &pc.paths[1-p].usage[f]
	cost, alternative := state.score(f), pc.paths[1-p].score(f)
	if !other.completed || other.failures > 0 || cost > 0 && alternative > 0 && cost+cost/4+20*time.Millisecond < alternative {
		pc.preferred[f] = p
	}
}

// Periodic snapshots on demand supplement native route notifications.
// A failed snapshot has no effect. No addresses leave the process.
func networkSnapshot() string {
	list, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var addresses []string
	for _, i := range list {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			return ""
		}
		for _, a := range addrs {
			addresses = append(addresses, i.Name+"="+a.String())
		}
	}
	sort.Strings(addresses)
	return "up:" + strings.Join(addresses, ";")
}

func (e *Engine) sampleNetwork() {
	now := time.Now()
	e.networkMu.Lock()
	defer e.networkMu.Unlock()
	if now.Before(e.nextSample) {
		return
	}
	e.nextSample = now.Add(3 * time.Second)
	current := e.snapshot()
	if current == "" {
		return
	}
	previous := e.network
	e.network = current
	if previous == "" || previous == current {
		return
	}
	e.networkChanged()
}

func (e *Engine) clearPeerPools() {
	e.mu.Lock()
	old := e.cache
	e.cache = make(map[string]*peerClient)
	e.mu.Unlock()
	for _, pc := range old {
		pc.closeIdle()
	}
}

func (e *Engine) getPeerClient(h config.Host) *peerClient { return e.peerFor(h, nil) }

func (e *Engine) peerFor(h config.Host, t *statusdiag.Trace) *peerClient {
	e.sampleNetwork()
	e.mu.Lock()
	defer e.mu.Unlock()
	if old := e.cache[h.NodeID]; old != nil {
		if old.host == h {
			t.Mark("peer_reuse")
			return old
		}
		old.closeIdle()
	}
	t.Mark("peer_create")
	pc := e.newPeerClient(h)
	e.cache[h.NodeID] = pc
	return pc
}

func (e *Engine) newPeerClient(h config.Host) *peerClient {
	pc := &peerClient{host: h, engine: e, born: time.Now()}
	pc.dialCtx, pc.retire = context.WithCancel(context.Background())
	if h.LANAddr != "" && e.dialer.LANDial != nil {
		pc.pools[lan] = pc.pool(lan)
	}
	if h.MeshName != "" && h.MeshIP != "" && h.MeshSecret != "" && e.dialer.MeshDial != nil && (e.dialer.MeshEnabled == nil || e.dialer.MeshEnabled()) {
		pc.pools[mesh] = pc.pool(mesh)
	}
	if e.lan == nil {
		pc.pools[direct] = pc.pool(direct)
	}
	for p, tr := range pc.pools {
		if tr != nil {
			pc.data[p] = pc.pool(peerPath(p))
			pc.data[p].MaxConnsPerHost = 6
		}
	}
	return pc
}

func (pc *peerClient) dial(ctx context.Context, p peerPath) (net.Conn, error) {
	start := time.Now()
	if pc.dialCtx != nil {
		child, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(pc.dialCtx, cancel)
		defer stop()
		ctx = child
	}
	if p == direct {
		pc.mu.Lock()
		s := pc.session
		pc.mu.Unlock()
		if s == nil {
			return nil, net.ErrClosed
		}
		return s.open(ctx)
	}
	d := pc.engine.dialer
	var raw net.Conn
	var err error
	if p == lan {
		limit := d.LANTimeout
		if limit <= 0 {
			limit = transport.LANDialTimeout
		}
		trial, stop := context.WithTimeout(ctx, limit)
		raw, err = d.LANDial(trial, pc.host.LANAddr)
		stop()
	} else {
		raw, err = d.MeshDial(ctx, pc.host)
	}
	if err != nil {
		return nil, err
	}
	cfg := pinnedTLSConfig(pc.host.NodeID)
	if pc.engine.store != nil {
		cfg.Certificates = []tls.Certificate{pc.engine.store.Certificate()}
	}
	conn := tls.Client(raw, cfg)
	handshake, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	t := statusdiag.From(ctx)
	t.Remaining("tls", handshake)
	err = conn.HandshakeContext(handshake)
	t.Result("tls_return", err)
	if err != nil {
		raw.Close()
		return nil, err
	}
	pc.mu.Lock()
	pc.paths[p].connect.success(time.Since(start))
	pc.mu.Unlock()
	return conn, nil
}

func (pc *peerClient) pool(p peerPath) *http.Transport {
	return &http.Transport{
		MaxIdleConnsPerHost:    8,
		DisableKeepAlives:      p == direct,
		MaxConnsPerHost:        16,
		IdleConnTimeout:        30 * time.Second,
		MaxResponseHeaderBytes: 16384,
		DisableCompression:     true,
		DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var t *statusdiag.Trace
			if statusdiag.From(ctx) != nil {
				ctx, t = statusdiag.Begin(ctx, "dial")
				defer t.Mark("dial_return")
			}
			if owner, ok := ctx.Value(peerDialKey{}).(context.Context); ok {
				child, cancel := context.WithCancel(ctx)
				defer cancel()
				cancelOwner := cancel
				if t != nil {
					cancelOwner = func() {
						t.Mark("owner_cancel")
						cancel()
					}
				}
				stop := context.AfterFunc(owner, cancelOwner)
				defer stop()
				if owner.Err() != nil {
					return nil, owner.Err()
				}
				ctx = child
			}
			return pc.dial(ctx, p)
		},
	}
}

// The transport closes Body even when it never obtained a connection.
// Keep the untouched source available for the other path in that case.
type pendingBody struct {
	io.ReadCloser
	acquired *atomic.Bool
}

func (b pendingBody) Close() error {
	if b.acquired.Load() {
		return b.ReadCloser.Close()
	}
	return nil
}

const executionHeader = "X-Octact-Execution-Us"

// Only the authenticated peer can supply this hint. Missing (legacy) or
// invalid durations retain the full elapsed time, including on a timeout.
func networkTime(res *http.Response, elapsed time.Duration) time.Duration {
	if res != nil {
		if us, err := strconv.ParseInt(res.Header.Get(executionHeader), 10, 64); err == nil && us > 0 && us < elapsed.Microseconds() {
			return elapsed - time.Duration(us)*time.Microsecond
		}
	}
	return elapsed
}

func (pc *peerClient) send(req *http.Request, p peerPath) (*http.Response, bool, error) {
	t := statusdiag.From(req.Context())
	t.Value("pool", int64(p))
	tr := pc.pools[p]
	if (req.URL.Path == "/v2/stream/fs" || req.URL.Path == blockPath+"part") && pc.data[p] != nil {
		tr = pc.data[p]
	}
	if tr == nil {
		return nil, false, errOffline
	}
	attempt, cancel := context.WithCancel(req.Context())
	defer cancel()
	ctx := context.WithValue(req.Context(), peerDialKey{}, attempt)
	var acquired atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		acquired.Store(true)
	}})
	wire := req.WithContext(ctx)
	wire.GetBody = nil
	if wire.Body != nil {
		wire.Body = pendingBody{wire.Body, &acquired}
	}
	var link *inlineOffer
	if p == mesh && isControlPath(req.URL.Path) && pc.engine.networkPort() != nil {
		t.Mark("offer")
		link = pc.offerLinks(wire)
		t.Mark("offered")
	}
	start := time.Now()
	t.At("roundtrip", start, 0)
	res, err := tr.RoundTrip(wire)
	t.Result("headers", err)
	if isControlPath(req.URL.Path) {
		pc.budget.control(p, networkTime(res, time.Since(start)), err != nil)
		if err == nil && res.StatusCode == 200 && res.Header.Get(syncHeader) == "1" {
			pc.delta.Store(true)
		}
	}
	if link != nil {
		if err == nil && res.StatusCode == 200 && res.Header.Get(featureHeader) == "direct-1 blocks-1" {
			pc.blocks.Store(true)
			if linkDecode(res.Header.Get(linkHeader), &link.a) && link.set.Matches(link.a.Candidates) {
				pc.upgrade(mesh, netip.Addr{}, netip.Addr{}, link)
			} else {
				link.set.Close()
				pc.tryDirect(mesh, netip.Addr{}, netip.Addr{})
			}
		} else {
			link.set.Close()
		}
	}
	if res != nil && (res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden) {
		res.Body.Close()
		return nil, true, errAuth
	}
	return res, acquired.Load(), err
}

func (pc *peerClient) roundTrip(req *http.Request, f traffic) (*http.Response, peerPath, error) {
	for _, p := range pc.order(f, time.Now()) {
		if p == mesh && (f == upload || f == download) && pc.engine.mesh != nil && !pc.engine.mesh.DataAvailable(req.Context(), pc.host) {
			pc.failed(p, f, false)
			continue
		}
		res, used, err := pc.send(req, p)
		if err == nil {
			return res, p, nil
		}
		if errors.Is(err, errAuth) {
			return nil, p, errAuth
		}
		if req.Context().Err() == nil || context.Cause(req.Context()) == protocol.ErrTimeout || errors.Is(req.Context().Err(), context.DeadlineExceeded) {
			pc.failed(p, f, !used)
		}
		if used {
			if req.Method != "GET" {
				return nil, p, protocol.ErrOutcomeUnknown
			}
			return nil, p, errOffline
		}
		if req.Context().Err() != nil {
			break
		}
	}
	return nil, lan, errOffline
}

func (e *Engine) dialPeerTLS(ctx context.Context, h config.Host) (net.Conn, string, error) {
	pc := e.getPeerClient(h)
	for _, p := range pc.order(control, time.Now()) {
		if pc.pools[p] == nil {
			continue
		}
		c, err := pc.dial(ctx, p)
		if err == nil {
			return c, p.String(), nil
		}
		if errors.Is(err, errAuth) {
			return nil, "", errAuth
		}
		if ctx.Err() != nil {
			break
		}
		pc.failed(p, control, true)
	}
	return nil, "", errOffline
}

type downloadSample struct {
	io.ReadCloser
	pc    *peerClient
	path  peerPath
	start time.Time
	ctx   context.Context
	eof   atomic.Bool
	done  bool
}

func (r *downloadSample) Read(buf []byte) (int, error) {
	n, err := r.ReadCloser.Read(buf)

	if !r.done && err != nil {
		r.done = true
		if err == io.EOF {
			r.eof.Store(true)
		} else if r.ctx.Err() == nil || context.Cause(r.ctx) == protocol.ErrTimeout {
			r.pc.failed(r.path, download, false)
		}
	}
	return n, err
}

// EOF by itself is not a receipt. The local receiver or the downstream
// peer must accept the complete archive before the source earns credit.
func (r *downloadSample) accepted(bytes int64) {
	if r.eof.Load() {
		r.pc.success(r.path, download, time.Since(r.start), bytes)
	}
}
