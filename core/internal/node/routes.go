package node

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
	"octact/core/internal/transport"
)

type peerPath int

const (
	lan peerPath = iota
	mesh
)

func (p peerPath) String() string {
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
)

// Only real requests update quality. The three classes share connection
// failures, but a successful status must not clear a file stall.
type quality struct {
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
	usage   [3]quality
}

type peerClient struct {
	host       config.Host
	engine     *Engine
	pools      [2]*http.Transport
	mu         sync.Mutex
	paths      [2]pathState
	preferred  [3]peerPath
	probeAfter [3]time.Time
}

func (pc *peerClient) closeIdle() {
	for _, tr := range pc.pools {
		if tr != nil {
			tr.CloseIdleConnections()
		}
	}
}

func (pc *peerClient) order(flow traffic, now time.Time) []peerPath {
	if pc.pools[mesh] == nil && pc.pools[lan] == nil {
		return nil
	}
	if pc.pools[mesh] == nil {
		return []peerPath{lan}
	}
	if pc.pools[lan] == nil {
		return []peerPath{mesh}
	}
	pc.mu.Lock()
	defer pc.mu.Unlock()
	a := pc.preferred[flow]
	b := 1 - a
	blocked := func(p peerPath) bool {
		return now.Before(pc.paths[p].connect.retry) || now.Before(pc.paths[p].usage[flow].retry)
	}
	score := func(p peerPath) time.Duration {
		path := pc.paths[p]
		q := path.usage[flow]
		if q.cost == 0 {
			return 0
		}
		return q.cost + q.jitter + path.connect.cost/8 + path.connect.jitter/4 + time.Duration(q.loss+path.connect.loss)*time.Millisecond
	}
	if blocked(a) && blocked(b) {
		return nil
	}
	if blocked(a) {
		a, b = b, a
	}
	// Explore only on a later, independent request. A real success is
	// required before the sampled route can become preferred.
	ca, cb := score(a), score(b)
	weak := ca > time.Second
	if flow != control {
		weak = ca > 4*time.Second
	}
	trial := !blocked(b) && !now.Before(pc.probeAfter[flow]) &&
		(pc.paths[b].usage[flow].failures > 0 || pc.paths[b].connect.failures > 0 || weak || b == lan && (cb == 0 || ca > 0 && cb > ca))
	if trial {
		pc.probeAfter[flow] = now.Add(20 * time.Second)
		return []peerPath{b, a}
	}
	if !blocked(b) && cb > 0 && ca > 0 && cb+cb/4+20*time.Millisecond < ca {
		a, b = b, a
	}
	return []peerPath{a, b}
}

func (pc *peerClient) failed(path peerPath, flow traffic, link bool) {
	now := time.Now()
	pc.mu.Lock()
	q := &pc.paths[path].usage[flow]
	if link {
		q = &pc.paths[path].connect
	}
	q.fail(now)
	repeated := q.failures >= 2
	if pc.preferred[flow] == path && pc.pools[1-path] != nil {
		pc.preferred[flow] = 1 - path
	}
	pc.probeAfter[flow] = q.retry
	pc.mu.Unlock()
	pc.pools[path].CloseIdleConnections()
	if repeated && path == mesh && pc.engine.mesh != nil {
		pc.engine.mesh.RefreshIdle(pc.host)
	}
}

func (pc *peerClient) success(p peerPath, f traffic, elapsed time.Duration, n int64) {
	if f != control {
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
	other := &pc.paths[1-p].usage[f]
	if other.cost == 0 || other.failures != 0 || state.usage[f].cost > 0 && state.usage[f].cost*5 < other.cost*4 {
		pc.preferred[f] = p
	}
}

// Sampling is demand driven; no monitor or background traffic is needed.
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
	e.clearPeerPools()
	if e.mesh != nil {
		e.mesh.RefreshIdle(config.Host{})
	}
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

func (e *Engine) getPeerClient(h config.Host) *peerClient {
	e.sampleNetwork()
	e.mu.Lock()
	defer e.mu.Unlock()
	if old := e.cache[h.NodeID]; old != nil {
		if old.host == h {
			return old
		}
		old.closeIdle()
	}
	pc := &peerClient{host: h, engine: e}
	if h.LANAddr != "" && e.dialer.LANDial != nil {
		pc.pools[lan] = pc.pool(lan)
	}
	if h.MeshName != "" && h.MeshIP != "" && h.MeshSecret != "" && e.dialer.MeshDial != nil && (e.dialer.MeshEnabled == nil || e.dialer.MeshEnabled()) {
		pc.pools[mesh] = pc.pool(mesh)
	}
	e.cache[h.NodeID] = pc
	return pc
}

func (pc *peerClient) dial(ctx context.Context, p peerPath) (net.Conn, error) {
	start := time.Now()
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
	conn := tls.Client(raw, pinnedTLSConfig(pc.host.NodeID))
	handshake, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	if err = conn.HandshakeContext(handshake); err != nil {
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
		MaxConnsPerHost:        16,
		IdleConnTimeout:        30 * time.Second,
		MaxResponseHeaderBytes: 16384,
		DisableCompression:     true,
		DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if owner, ok := ctx.Value(peerDialKey{}).(context.Context); ok {
				child, cancel := context.WithCancel(ctx)
				defer cancel()
				stop := context.AfterFunc(owner, cancel)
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

func (pc *peerClient) send(req *http.Request, p peerPath) (*http.Response, bool, error) {
	tr := pc.pools[p]
	if tr == nil {
		return nil, false, errOffline
	}
	attempt, cancel := context.WithCancel(req.Context())
	defer cancel()
	ctx := context.WithValue(req.Context(), peerDialKey{}, attempt)
	var acquired atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { acquired.Store(true) }})
	wire := req.WithContext(ctx)
	wire.GetBody = nil
	if wire.Body != nil {
		wire.Body = pendingBody{wire.Body, &acquired}
	}
	res, err := tr.RoundTrip(wire)
	if res != nil && (res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden) {
		res.Body.Close()
		return nil, true, errAuth
	}
	return res, acquired.Load(), err
}

func (pc *peerClient) roundTrip(req *http.Request, f traffic) (*http.Response, peerPath, error) {
	for _, p := range pc.order(f, time.Now()) {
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
	n     int64
	done  bool
}

func (r *downloadSample) Read(buf []byte) (int, error) {
	n, err := r.ReadCloser.Read(buf)
	r.n += int64(n)
	if !r.done && err != nil {
		r.done = true
		if err == io.EOF {
			r.pc.success(r.path, download, time.Since(r.start), r.n)
		} else if r.ctx.Err() == nil || context.Cause(r.ctx) == protocol.ErrTimeout {
			r.pc.failed(r.path, download, false)
		}
	}
	return n, err
}
