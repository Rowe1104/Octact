// Package node owns the Octact v2 peer-to-peer engine. Every node acts as both
// inbound server (LAN TLS 1.3 + EasyTier cross-network mesh) and outbound client
// for multi-host concurrent operations, controlled locally via /v2/* loopback API.
package node

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/mcp"
	"octact/core/internal/protocol"
	"octact/core/internal/setup"
	"octact/core/internal/statusdiag"
	"octact/core/internal/transport"
	"octact/core/ports"
)

// NativeOnly is a build-time restriction, independent of saved preferences.
const NativeOnly = transport.BuildPolicy == transport.NativeTCP

type Native = ports.Host

type Engine struct {
	native      Native
	lan         ports.LANOnly
	files       *lanFiles
	execPeers   map[string]uint64
	dir         string
	version     string
	store       *config.Store
	log         *audit.Journal
	api         *localapi.Server
	invites     inviteHandler
	endpoint    *inviteEndpoint
	server      *http.Server
	direct      *chanListener
	directSlots chan struct{}
	blocks      blockTable
	mesh        transport.MeshRuntime
	dialer      *transport.PeerDialer
	addr        string

	showWindow    func(context.Context) error
	traySupported func() bool
	boundConfig   string

	mu        sync.Mutex
	activity  activity
	closing   bool
	requests  int
	transfers sync.WaitGroup
	sockets   map[net.Conn]struct{}
	hijacked  map[net.Conn]net.Conn // peer to target
	inbound   inboundTracker
	cache     map[string]*peerClient
	procs     map[string]*managedProc
	ptys      map[string]*managedPTY
	tunnels   map[string]*activeTunnel
	gui       ports.Desktop
	guiOnce   sync.Once
	ocrBusy   atomic.Bool
	ocrHelper ocrRuntime
	snapshots snapshotCache

	generation atomic.Uint64
	routeEpoch atomic.Uint64
	routeSlots chan struct{}
	reprobing  atomic.Bool
	networkMu  sync.Mutex
	network    string
	nextSample time.Time
	snapshot   func() string
	lifecycle  sync.Mutex
	ctx        context.Context
	cancel     context.CancelFunc
	done       chan struct{}
	closeErr   error
}

func New(native Native, dir, version string) *Engine {
	lan, _ := native.(ports.LANOnly)
	return &Engine{
		routeSlots: make(chan struct{}, 16),

		native:   native,
		lan:      lan,
		snapshot: networkSnapshot,
		dir:      dir,
		version:  version,
		done:     make(chan struct{}),
		log:      audit.NewJournal(dir),
		sockets:  make(map[net.Conn]struct{}),
		hijacked: make(map[net.Conn]net.Conn),
		cache:    make(map[string]*peerClient),
		procs:    make(map[string]*managedProc),
		ptys:     make(map[string]*managedPTY),
		tunnels:  make(map[string]*activeTunnel),
	}
}

type chanListener struct {
	addr   net.Addr
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newChanListener(addr net.Addr) *chanListener {
	return &chanListener{
		addr:   addr,
		conns:  make(chan net.Conn, 64),
		closed: make(chan struct{}),
	}
}

func (l *chanListener) Push(c net.Conn) {
	select {
	case l.conns <- c:
	case <-l.closed:
		_ = c.Close()
	}
}

func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *chanListener) Close() error {
	l.once.Do(func() {
		close(l.closed)
		for {
			select {
			case c := <-l.conns:
				_ = c.Close()
			default:
				return
			}
		}
	})
	return nil
}

func (l *chanListener) Addr() net.Addr { return l.addr }

func listenLAN(addr string) (net.Listener, error) {
	h, p, e := net.SplitHostPort(addr)
	if e != nil {
		return nil, e
	}
	port, _ := strconv.Atoi(p)
	for i := 0; i < 32 && port+i <= 65535; i++ {
		ln, err := net.Listen("tcp", net.JoinHostPort(h, strconv.Itoa(port+i)))
		if err == nil {
			return ln, nil
		}
		e = err
		if port != 7680 {
			break
		}
	}
	return nil, e
}

func advertise(bound *net.TCPAddr) string {
	port := strconv.Itoa(bound.Port)
	ifaces, err := net.Interfaces()
	if err != nil {
		return net.JoinHostPort("127.0.0.1", port)
	}
	var candidates []net.IP
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagRunning == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := n.IP.To4()
			if ip4 != nil && ip4.IsPrivate() {
				candidates = append(candidates, ip4)
			}
		}
	}
	if len(candidates) == 0 {
		return net.JoinHostPort("127.0.0.1", port)
	}
	if NativeOnly {
		return net.JoinHostPort(candidates[0].String(), port)
	}
	// Prefer the OS default-route interface IP when available (UDP Dial does a
	// pure local routing table lookup without transmitting any packet).
	if c, err := net.Dial("udp4", "192.0.2.1:80"); err == nil {
		localIP := c.LocalAddr().(*net.UDPAddr).IP.To4()
		_ = c.Close()
		if localIP != nil {
			for _, ip := range candidates {
				if ip.Equal(localIP) {
					return net.JoinHostPort(ip.String(), port)
				}
			}
		}
	}
	return net.JoinHostPort(candidates[0].String(), port)
}

func (e *Engine) Addr() string { return e.addr }

// Only the experimental foreground entry supplies an endpoint. Never
// derive it from saved settings, a wildcard listener or an invitation.
type invitePath interface {
	listen(context.Context, *tls.Config) (net.Listener, error)
	Remote() string
	Available() bool
}

// A disposable ICE round may further limit the local API and record only
// fixed phase labels. Ordinary invitation processes leave both hooks unset.
type inviteEndpoint struct {
	allowLocal func(string) bool
	trace      func(string, string)
	peer       string
	path       invitePath
	dialer     *transport.PeerDialer
	dialQUIC   func(context.Context, *tls.Config) (net.Conn, error)
}

func (e *Engine) Start(parent context.Context) error {
	return e.start(parent, startOptions{})
}

// Deny MCP at the HTTP boundary without changing the pairing store's
// capability checks for ordinary status-only hosts.
type inviteAPIFiles struct{ config.Files }

func (inviteAPIFiles) StatusOnly() bool { return true }

type startOptions struct {
	files     *lanFiles
	execPeers map[string]uint64
	endpoint  *inviteEndpoint
}

func (e *Engine) start(parent context.Context, opts startOptions) error {
	files, execPeers, endpoint := opts.files, opts.execPeers, opts.endpoint
	e.lifecycle.Lock()
	defer e.lifecycle.Unlock()
	if e.cancel != nil {
		return errors.New("ERR_ALREADY_STARTED")
	}
	if parent.Err() != nil {
		return parent.Err()
	}
	s, err := config.Open(e.native, e.dir)
	if err != nil {
		return err
	}
	for id := range execPeers {
		h, ok := s.Find(id)
		if !ok || h.NodeID != id || id == s.Settings().NodeID {
			s.Close()
			return protocol.Code("ERR_UNKNOWN_HOST")
		}
		execPeers[id] = h.Registration
	}
	if files != nil {
		if err = files.bind(s); err != nil {
			s.Close()
			return err
		}
	}
	cfg := s.Settings()
	tlsCfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		ClientAuth:   tls.RequestClientCert,
		Certificates: []tls.Certificate{s.Certificate()},
	}
	var ln net.Listener
	if endpoint != nil {
		if !NativeOnly || endpoint.peer == cfg.NodeID || len(execPeers) != 0 || files != nil || e.lan != nil || ports.StatusOnly(e.native) {
			s.Close()
			return protocol.ErrParams
		}
		// Both dedicated transports use a single immutable certificate pin.
		tlsCfg.MaxVersion = tls.VersionTLS13
		tlsCfg.SessionTicketsDisabled = true
		tlsCfg.ClientAuth = tls.RequireAnyClientCert
		tlsCfg.VerifyConnection = pinnedTLSConfig(endpoint.peer).VerifyConnection
		ln, err = endpoint.path.listen(parent, tlsCfg)
	} else if e.lan != nil {
		ln, err = e.lan.ListenLAN(parent, cfg.ListenAddr)
	} else {
		ln, err = listenLAN(cfg.ListenAddr)
	}
	if err != nil {
		s.Close()
		return err
	}
	e.store = s
	e.endpoint = endpoint
	if endpoint != nil && endpoint.trace != nil {
		endpoint.trace("node", "listener_ready")
	}
	e.boundConfig = cfg.ListenAddr
	e.addr = ln.Addr().String()
	if bound, ok := ln.Addr().(*net.TCPAddr); endpoint == nil && e.lan == nil && ok && bound.IP.IsUnspecified() {
		e.addr = advertise(bound)
	}
	if NativeOnly {
		e.invites, err = e.openInvites()
		if err != nil {
			ln.Close()
			s.Close()
			return err
		}
	}
	ctx, cancel := context.WithCancel(parent)
	e.ctx = ctx

	multi := newChanListener(ln.Addr())
	e.server = &http.Server{
		Handler:           http.HandlerFunc(e.handlePeer),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16384,
		ConnState:         e.track,
		ConnContext:       timedPeerContext,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		TLSNextProto:      make(map[string]func(*http.Server, *tls.Conn, http.Handler)),
	}
	// Publish the dialer before the local API can accept its first request.
	if endpoint != nil {
		// net/http diagnostics include addresses and untrusted TLS input.
		e.server.ErrorLog = log.New(inviteServerLog{e.log}, "", 0)
		e.dialer = endpoint.dialer
	} else if e.lan != nil {
		e.dialer = e.lanDialer()
	} else {
		if transport.BuildPolicy.Allows(direct) {
			e.direct = newChanListener(ln.Addr())
			e.directSlots = make(chan struct{}, 16)
		}
		e.mesh, e.dialer = transport.NewPeerStack(ctx, cfg, multi.Push, e.networkPort())
	}
	if e.mesh != nil && cfg.EasyTierEnabled {
		e.mesh.Start(true, transport.MeshConfig{
			Hostname:   cfg.Name,
			MeshName:   cfg.MeshName,
			MeshSecret: cfg.MeshSecret,
			IPv4:       cfg.MeshIP(),
			RelayPeers: cfg.RelayPeers,
		})
	}
	e.files = files
	e.execPeers = execPeers
	var apiFS config.Files = e.native
	if endpoint != nil && endpoint.allowLocal != nil {
		apiFS = inviteAPIFiles{apiFS}
	}
	e.api, err = localapi.StartWithLANAccess(ctx, apiFS, e.dir, e.version, e.dispatch, cancel, localapi.LANAccess{
		LANFiles: files != nil, LANExec: len(execPeers) != 0,
	})
	if err != nil {
		cancel()
		if e.mesh != nil {
			e.mesh.Close()
		}
		ln.Close()
		multi.Close()
		// Store.Close retires the pairing slot under the instance lock.
		s.Close()
		return err
	}
	e.cancel = cancel
	e.watchNetwork(ctx)
	go e.reapBlocks(ctx)
	go e.inbound.run(ctx)

	// A QUIC stream is already mutually authenticated. Never nest TCP TLS
	// inside the stream or publish an additional TCP listener.
	var incoming net.Listener = tls.NewListener(multi, tlsCfg)
	if endpoint != nil && endpoint.dialQUIC != nil {
		incoming = multi
		e.server.SetKeepAlivesEnabled(false)
	}

	lanDone := make(chan struct{})
	go func() {
		defer close(lanDone)
		for {
			c, err := ln.Accept()
			if err != nil {
				if endpoint != nil && endpoint.dialQUIC != nil {
					cancel()
				}
				return
			}
			multi.Push(c)
		}
	}()

	if e.direct != nil {
		go func() { _ = e.server.Serve(e.direct) }()
	}
	served := make(chan struct{})
	go func() {
		defer close(served)
		if !errors.Is(e.server.Serve(incoming), http.ErrServerClosed) {
			cancel()
		}
	}()

	go func() {
		<-ctx.Done()
		if e.invites != nil {
			e.invites.Close()
		}
		deadline, stop := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer stop()
		e.closeAllResources()
		listenErr := ln.Close()
		_ = multi.Close()
		if e.direct != nil {
			_ = e.direct.Close()
		}
		a := e.server.Close()
		if endpoint != nil && endpoint.dialQUIC != nil {
			a = errors.Join(a, listenErr)
		}
		<-lanDone
		<-served
		if e.mesh != nil {
			e.mesh.Close()
		}
		b := e.api.Close(deadline)
		e.transfers.Wait()
		if files != nil {
			b = errors.Join(b, files.close())
		}
		e.expireBlocks(true)
		e.mu.Lock()
		for _, c := range e.cache {
			c.closeIdle()
		}
		e.mu.Unlock()
		e.closeErr = errors.Join(a, b, s.Close())
		close(e.done)
	}()
	return nil
}

func (e *Engine) closeAllResources() {
	e.ocrHelper.shutdown()
	e.mu.Lock()
	e.closing = true
	procs := make([]*managedProc, 0, len(e.procs))
	for _, p := range e.procs {
		procs = append(procs, p)
	}
	ptys := make([]*managedPTY, 0, len(e.ptys))
	for _, t := range e.ptys {
		ptys = append(ptys, t)
	}
	tunnels := make([]*activeTunnel, 0, len(e.tunnels))
	for _, t := range e.tunnels {
		tunnels = append(tunnels, t)
	}
	hijacked := make([]net.Conn, 0, len(e.hijacked))
	for c, target := range e.hijacked {
		hijacked = append(hijacked, c, target)
	}
	e.mu.Unlock()

	for _, t := range tunnels {
		t.close()
	}
	for _, c := range hijacked {
		_ = c.Close()
	}
	for _, p := range procs {
		_ = p.killIfRunning(true)
	}
	for _, t := range ptys {
		t.close()
	}
}

func (e *Engine) Done() <-chan struct{} { return e.done }

func (e *Engine) Stop(ctx context.Context) error {
	e.lifecycle.Lock()
	cancel := e.cancel
	e.lifecycle.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-e.done:
		return e.closeErr
	}
}

// Do not reproduce addresses, TLS input or panic output from net/http.
type inviteServerLog struct{ journal *audit.Journal }

func (l inviteServerLog) Write(data []byte) (int, error) {
	l.journal.Record(audit.DirectionInbound, "remote:unknown", "local", "invite_transport", 0, protocol.ErrIO.Error())
	return len(data), nil
}

func (e *Engine) track(c net.Conn, state http.ConnState) {
	e.mu.Lock()
	switch state {
	case http.StateNew:
		// Bound concurrent peer handshakes separately from outbound requests.
		if NativeOnly && e.endpoint != nil && len(e.sockets) >= 5 {
			e.mu.Unlock()
			c.Close()
			return
		}
		e.sockets[c] = struct{}{}
	case http.StateClosed, http.StateHijacked:
		delete(e.sockets, c)
	}
	e.mu.Unlock()
	if state == http.StateClosed {
		// A closed HTTP stream does not close its parent QUIC session.
		e.inbound.closed(c)
	}
}

func (e *Engine) resetToken() error {
	e.inbound.mu.Lock()
	if err := e.store.Update(func(c *config.Settings) { c.Token = config.Secret() }); err != nil {
		e.inbound.mu.Unlock()
		return err
	}
	e.mu.Lock()
	conns := make([]net.Conn, 0, len(e.sockets)+len(e.hijacked))
	for c := range e.sockets {
		conns = append(conns, c)
	}
	for c, target := range e.hijacked {
		conns = append(conns, c, target)
	}
	e.mu.Unlock()
	clear(e.inbound.peers)
	clear(e.inbound.conns)
	e.inbound.changed()
	e.inbound.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
	e.expireBlocks(true)
	return nil
}

type Status struct {
	peerStatus
	connectionInfo
	Connection string `json:"connection,omitempty"`
	Latency    *int64 `json:"latency_ms,omitempty"`
}

type peerStatus = protocol.PeerStatus

func validStatusText(fields ...string) bool {
	for _, field := range fields {
		if !utf8.ValidString(field) || strings.ContainsRune(field, utf8.RuneError) {
			return false
		}
	}
	return true
}

func (e *Engine) localStatus() (Status, error) {
	c := e.store.Settings()
	active := e.ActiveSessions()
	hostname, err := os.Hostname()
	if err != nil {
		return Status{}, err
	}
	mem, avail, disk, free, err := e.native.Overview(e.dir)
	if err != nil {
		return Status{}, err
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	if runtime.GOOS == "windows" {
		shell = "cmd.exe"
	}
	if (e.lan != nil || e.endpoint != nil) && !validStatusText(shell, hostname, e.version) {
		return Status{}, protocol.ErrEncoding
	}
	etConn := e.mesh != nil && e.mesh.Connected()
	meshIP := ""
	if e.lan == nil && transport.BuildPolicy.Allows(mesh) {
		meshIP = c.MeshIP()
	}
	return Status{peerStatus: peerStatus{
		NodeID:            c.NodeID,
		Name:              c.Name,
		Hostname:          hostname,
		OS:                runtime.GOOS,
		Arch:              runtime.GOARCH,
		Display:           e.native.Desktop() != "headless",
		Shell:             shell,
		Version:           e.version,
		CPUs:              runtime.NumCPU(),
		Memory:            mem,
		Available:         avail,
		Disk:              disk,
		Free:              free,
		Active:            active,
		EasyTierEnabled:   e.lan == nil && transport.BuildPolicy.Allows(mesh) && c.EasyTierEnabled,
		EasyTierConnected: etConn,
		MeshIP:            meshIP,
	}}, nil
}

func (e *Engine) peerAuthorized(r *http.Request) bool {
	return e.store.AcceptsBearer(r.Header.Get("Authorization"))
}

type inviteHandler interface {
	Close()
	serve(http.ResponseWriter, *http.Request)
	local(context.Context, string, json.RawMessage) (value any, peer string, err error)
}

func (e *Engine) peerSource(r *http.Request) string {
	id := r.Header.Get("X-Octact-Peer")
	if config.ValidFingerprint(id) {
		return "remote:" + id
	}
	return "remote:unknown"
}

func (e *Engine) handlePeer(w http.ResponseWriter, r *http.Request) {
	if !e.admitRequest() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer e.finishRequest()
	// Invitation credentials must never enter the Bearer/RPC handler.
	if NativeOnly && (e.endpoint != nil || e.invites != nil && strings.HasPrefix(r.URL.Path, "/v2/invite/")) {
		if e.invites == nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		e.invites.serve(w, r)
		return
	}
	conn, _ := r.Context().Value(peerConnKey{}).(net.Conn)
	stream, quicStream := conn.(*directStream)
	var t *statusdiag.Trace
	if r.Method == "GET" && r.URL.Path == "/v2/status" && r.URL.RawQuery == "" && statusdiag.Enabled() {
		ctx, trace := statusdiag.Begin(r.Context(), "inbound")
		t = trace
		r = r.WithContext(ctx)
		if c, ok := ctx.Value(timingKey{}).(connectionTiming); ok {
			if !c.accept.IsZero() {
				t.At("accept", c.accept, c.id)
			}
			t.At("http_conn", c.http, c.id)
			t.Value("request", int64(c.path))
			if quicStream && stream.Stream != nil {
				t.Value("stream", int64(stream.StreamID()))
			}
		}
		defer t.Mark("handler_return")
	}
	t.Mark("authorize")
	e.inbound.mu.Lock()
	if !e.peerAuthorized(r) || quicStream && stream.peer != r.Header.Get("X-Octact-Peer") {
		e.inbound.mu.Unlock()
		t.Mark("auth_failed")
		e.log.RecordTimed(t, audit.DirectionInbound, e.peerSource(r), "local", "host_status", 0, "ERR_AUTH")
		w.Header().Set("Connection", "close")
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	e.inbound.record(r, conn)
	e.inbound.mu.Unlock()
	t.Mark("authorized")
	// Apply the capability boundary before link negotiation, RPC, streams
	// and block handlers. Never advertise unsupported upgrades.
	if ports.StatusOnly(e.native) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/v2/status" && r.URL.RawQuery == "":
			e.handlePeerStatus(w, r)
		case r.Method == "POST" && r.URL.Path == "/v2/rpc/host_status" && r.URL.RawQuery == "":
			e.handlePeerRPC(w, r)
		default:
			e.log.Record(audit.DirectionInbound, e.peerSource(r), "local", inboundAction(r.URL.Path), 0, protocol.ErrUnavailable.Error())
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(localapi.ErrorResponse(protocol.ErrUnavailable))
		}
		return
	}
	if business(inboundAction(r.URL.Path)) {
		if !e.enter() {
			e.log.Record(audit.DirectionInbound, e.peerSource(r), "local", inboundAction(r.URL.Path), 0, protocol.ErrBusy.Error())
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(localapi.ErrorResponse(protocol.ErrBusy))
			return
		}
		defer e.leave()
	}
	if !quicStream && isControlPath(r.URL.Path) {
		t.Mark("answer")
		e.answerLinks(w, r)
		t.Mark("answered")
	}
	switch {
	case strings.HasPrefix(r.URL.Path, blockPath):
		e.handleBlocks(w, r)
	case transport.BuildPolicy.Allows(direct) && !quicStream && r.Method == "POST" && r.URL.Path == "/v2/direct":
		e.handleDirect(w, r)
	case r.Method == "GET" && r.URL.Path == "/v2/status" && r.URL.RawQuery == "":
		if verifiedCaller(r) {
			w.Header().Set(syncHeader, "1")
		}
		advertiseCapabilities(w.Header(), transport.BuildPolicy)
		e.handlePeerStatus(w, r)
	case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v2/rpc/"):
		e.handlePeerRPC(w, r)
	case r.URL.Path == "/v2/stream/fs" && (r.Method == "GET" || r.Method == "PUT"):
		e.handleStreamFS(w, r)
	case r.Method == "POST" && r.URL.Path == "/v2/stream/tunnel":
		e.handleStreamTunnel(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (e *Engine) handlePeerStatus(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	t := statusdiag.From(r.Context())
	source := e.peerSource(r)
	t.Mark("collect")
	v, err := e.localStatus()
	t.Result("collected", err)
	if err != nil {
		e.log.RecordTimed(t, audit.DirectionInbound, source, "local", "host_status", time.Since(start), "ERR_STATUS")
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	raw, err := json.Marshal(v)
	t.Result("encoded", err)
	if err != nil {
		e.log.RecordTimed(t, audit.DirectionInbound, source, "local", "host_status", time.Since(start), "ERR_IO")
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	e.log.RecordTimed(t, audit.DirectionInbound, source, "local", "host_status", time.Since(start), "")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if bits := e.terminalStatus(r.Header.Get(terminalHeader)); bits != "" {
		w.Header().Set(terminalHeader, bits)
	}
	t.Mark("write")
	_, err = w.Write(append(raw, '\n'))
	t.Result("wrote", err)
}

func isRemoteCallable(action string) bool {
	switch action {
	case "host_status", "exec",
		"fs_list", "fs_read", "fs_write",
		"log_tail",
		"process_list", "process_start", "process_kill",
		"pty_open", "pty_io", "pty_close",
		"gui_windows", "gui_snapshot", "gui_capture", "gui_ocr", "gui_act", "gui_wait":
		return true
	}
	return false
}

func (e *Engine) handlePeerRPC(w http.ResponseWriter, r *http.Request) {
	action, _ := strings.CutPrefix(r.URL.Path, "/v2/rpc/")
	start := time.Now()
	source := e.peerSource(r)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if !isRemoteCallable(action) || strings.Contains(action, "/") {
		code := "ERR_UNKNOWN_METHOD"
		e.log.Record(audit.DirectionInbound, source, "local", action, time.Since(start), code)
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error_code": code})
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20))
	if err != nil || !utf8.Valid(data) || !json.Valid(data) {
		code := "ERR_INVALID_PARAMS"
		e.log.Record(audit.DirectionInbound, source, "local", action, time.Since(start), code)
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error_code": code})
		return
	}
	execStart := time.Now()
	ctx, cancel := localapi.WithActivationBudget(r.Context(), r.Header, action, data)
	defer cancel()
	// A bearer alone cannot establish the caller's observation scope.
	if (action == "gui_snapshot" || action == "gui_act" || action == "gui_wait") && verifiedCaller(r) {
		ctx = withSnapshotScope(ctx, source)
	}
	v, err := e.executeLocal(ctx, action, data)
	w.Header().Set(executionHeader, strconv.FormatInt(time.Since(execStart).Microseconds(), 10))
	if err != nil {
		code := err.Error()
		e.log.Record(audit.DirectionInbound, source, "local", action, time.Since(start), code)
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(localapi.ErrorResponse(err))
		return
	}
	raw, err := json.Marshal(v)
	if err != nil {
		code := "ERR_IO"
		e.log.Record(audit.DirectionInbound, source, "local", action, time.Since(start), code)
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error_code": code})
		return
	}
	// Persist inbound audit synchronously before writing response bytes.
	e.log.Record(audit.DirectionInbound, source, "local", action, time.Since(start), "")
	if _, err := w.Write(append(raw, '\n')); err == nil {
		e.incomingSuccess(r, action, raw)
	}
}

func pinnedTLSConfig(pin string) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if !config.MatchesPeer(cs, pin) {
				return errAuth
			}
			return nil
		},
	}
}

// net/http detaches a pool dial from the request's cancellation. A mesh
// handshake can otherwise outlive the operation that requested it. Keep the
// initiating attempt cancellable until a connection (new or idle) serves it.
type peerDialKey struct{}

// probeTOFU dials an unpinned address once during manual hosts_add without fp,
// verifies the access token via /v2/status, and extracts the leaf cert SHA-256 fingerprint.
func (e *Engine) probeTOFU(ctx context.Context, addr, token string) (string, Status, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var d net.Dialer
	raw, err := d.DialContext(probeCtx, "tcp", addr)
	if err != nil {
		return "", Status{}, errOffline
	}
	var fp string
	tconn := tls.Client(raw, &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) != 1 {
				return errAuth
			}
			leaf := cs.PeerCertificates[0]
			now := time.Now()
			if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) || leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) != nil {
				return errAuth
			}
			fp = config.NodeID(leaf.Raw)
			return nil
		},
	})
	if err := tconn.HandshakeContext(probeCtx); err != nil {
		_ = raw.Close()
		return "", Status{}, errAuth
	}
	_ = tconn.Close()
	if !config.ValidFingerprint(fp) {
		return "", Status{}, errAuth
	}
	tmpHost := config.Host{Alias: "probe", NodeID: fp, LANAddr: addr, Token: token}
	st, _, err := e.remoteStatus(probeCtx, tmpHost)
	if err != nil {
		return "", Status{}, err
	}
	return fp, st, nil
}

var errAuth = errors.New("ERR_AUTH")
var errOffline = errors.New("ERR_NODE_UNREACHABLE")

func (e *Engine) remoteStatus(parent context.Context, h config.Host) (Status, string, error) {
	return e.probeStatus(parent, h, false)
}

func (e *Engine) probeStatus(parent context.Context, h config.Host, namedMCP bool) (Status, string, error) {
	deadline := time.Now().Add(transport.StatusProbeTimeout)
	t := statusdiag.From(parent)
	t.Mark("peer")
	pc := e.peerFor(h, t)
	t.Mark("peer_ready")
	return pc.probeStatus(parent, deadline, namedMCP)
}

func (pc *peerClient) probeStatus(parent context.Context, deadline time.Time, namedMCP bool) (Status, string, error) {
	e, h := pc.engine, pc.host
	t := statusdiag.From(parent)
	req, err := http.NewRequestWithContext(parent, "GET", "https://"+h.LANAddr+"/v2/status", nil)
	if err != nil {
		return Status{}, "", errOffline
	}
	req.Header.Set("Authorization", "Bearer "+h.Token)
	setPeerHeaders(req, e.store.Settings())
	var bits string
	if apply := e.terminalProbe(h.NodeID, req.Header); apply != nil {
		defer func() { apply(bits) }()
	}
	paths := pc.order(statusProbe, time.Now())
	for i, p := range paths {
		if parent.Err() != nil || !time.Now().Before(deadline) {
			break
		}
		until := deadline
		if i < len(paths)-1 {
			// Leave the other candidate part of the original five-second budget.
			budget := 2 * time.Second
			if p == mesh {
				budget = 3 * time.Second
				if pc.placeholder() && e.networkPort() != nil {
					budget = 4600 * time.Millisecond
				}
			}
			if p == direct {
				budget = 4 * time.Second
			}
			if limit := time.Now().Add(budget); limit.Before(until) {
				until = limit
			}
		}
		// Only the initial foreign mesh attempt can borrow the prime budget.
		// Share one cutoff across opening, virtual dial, TLS and the full body.
		// Keep the normal slot for any other candidate.
		pathStart := time.Now()
		prepared := false
		if namedMCP && p == mesh && e.dialer.PrepareMesh != nil && pc.coldMesh() {
			join, cancel := context.WithDeadline(parent, until.Add(meshPrimeBudget))
			retire := context.AfterFunc(pc.dialCtx, cancel)
			prepared, err = e.dialer.PrepareMesh(join, h)
			retire()
			cancel()
			if parent.Err() != nil || pc.dialCtx.Err() != nil {
				observeStatus(t, p, pathStart, pathFailed)
				break
			}
			if err != nil {
				deadline = deadline.Add(min(time.Since(pathStart), meshPrimeBudget))
				observeStatus(t, p, pathStart, pathFailed)
				pc.failed(p, statusProbe, true)
				continue
			}
			if prepared {
				until = until.Add(meshPrimeBudget)
			}
		}
		trial, stop := context.WithDeadline(parent, until)
		if prepared {
			trial = transport.WithPreparedStatus(trial)
		}
		start := time.Now()
		t.At("attempt", start, int64(p))
		var local, remote netip.Addr
		var sample connectionSample
		trial = httptrace.WithClientTrace(trial, &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
			local = addrIP(info.Conn.LocalAddr())
			remote = addrIP(info.Conn.RemoteAddr())
			sample = e.observeConnection(p, info.Conn)
		}})
		wire := req.WithContext(trial)
		if t != nil {
			wire = traceRequest(wire, t)
		}
		// Keep the inline sockets private until the status identity is verified.
		var link *inlineOffer
		if p == mesh && e.networkPort() != nil {
			t.Mark("offer")
			link = pc.offerLinks(wire)
			defer func() {
				if link != nil {
					link.set.Close()
				}
			}()
			t.Mark("offered")
		}
		res, used, err := pc.send(wire, p)
		if t != nil {
			end := time.Now()
			t.At("sent", end, int64(p))
			if namedMCP {
				statusdiag.Attempt(p.String(), used, end.Sub(start))
			}
		}
		if errors.Is(err, errAuth) {
			observeStatus(t, p, pathStart, pathRejected)
			stop()
			return Status{}, "", errAuth
		}
		if err == nil {
			bodyStart := time.Now()
			data, readErr := io.ReadAll(io.LimitReader(res.Body, 16384))
			res.Body.Close()
			var status Status
			valid := readErr == nil && len(data) < 16384 && res.StatusCode == http.StatusOK && json.Unmarshal(data, &status.peerStatus) == nil
			if t != nil {
				end := time.Now()
				t.At("body", bodyStart, 0)
				t.At("decoded", end, 0)
				if namedMCP {
					statusdiag.Body(end.Sub(bodyStart), valid, trial.Err() != nil)
				}
			}
			if valid && e.lan != nil && !validStatusText(status.Name, status.Hostname, status.OS, status.Arch, status.Shell, status.Version, status.MeshIP) {
				observeStatus(t, p, pathStart, pathFailed)
				stop()
				return Status{}, "", protocol.ErrEncoding
			}
			if valid && status.NodeID != h.NodeID {
				t.Mark("mismatch")
				observeStatus(t, p, pathStart, pathRejected)
				stop()
				return Status{}, "", errAuth
			}
			if valid && trial.Err() == nil {
				t.Mark("verified")
				observeStatus(t, p, pathStart, pathVerified)
				bits = res.Header.Get(terminalHeader)
				stop()
				pc.success(p, statusProbe, time.Since(start), 0)
				// Never trust a peer's claims about the caller's connection.
				status.connectionInfo = sample.result(pc)
				caps := statusCapabilities(res.Header, transport.BuildPolicy)
				pc.blocks.Store(caps.blocks)
				pc.delta.Store(caps.sync)
				if caps.upgrade && link != nil {
					pc.acceptLinks(link, res.Header)
					link = nil // acceptLinks takes ownership
				} else if caps.upgrade && e.networkPort() != nil {
					pc.tryDirect(p, local, remote)
				}
				return status, p.String(), nil
			}
		}
		observeStatus(t, p, pathStart, pathFailed)
		stop()
		if parent.Err() != nil {
			break
		}
		if prepared {
			deadline = deadline.Add(min(time.Since(pathStart), meshPrimeBudget))
		}
		pc.failed(p, statusProbe, !used)
	}
	return Status{}, "", errOffline
}

func (e *Engine) callRemoteRPC(ctx context.Context, h config.Host, action string, body json.RawMessage) (json.RawMessage, error) {
	pc := e.getPeerClient(h)
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+h.LANAddr+"/v2/rpc/"+action, bytes.NewReader(body))
	if err != nil {
		return nil, errOffline
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+h.Token)
	setPeerHeaders(req, e.store.Settings())
	localapi.SetActivationBudget(req, action, body)
	start := time.Now()
	res, path, err := pc.roundTrip(req, control)
	if errors.Is(err, errAuth) {
		return nil, errAuth
	}
	if err != nil {
		if errors.Is(err, protocol.ErrOutcomeUnknown) {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, protocol.ErrTimeout
		}
		return nil, errOffline
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return nil, errAuth
	}
	if e.lan != nil && action == "exec" {
		reply, err := readLANExecReply(res)
		if err == nil {
			pc.success(path, control, networkTime(res, time.Since(start)), 0)
		} else if err == protocol.ErrOutcomeUnknown {
			pc.failed(path, control, false)
		}
		return reply, err
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		pc.failed(path, control, false)
		return nil, protocol.ErrOutcomeUnknown
	}
	if res.StatusCode != http.StatusOK {
		var errBody localapi.ActionError
		if json.Unmarshal(data, &errBody) == nil && strings.HasPrefix(errBody.Code, "ERR_") {
			return nil, errBody.RequestError(action, body)
		}
		return nil, errOffline
	}
	if !json.Valid(data) {
		pc.failed(path, control, false)
		return nil, protocol.ErrOutcomeUnknown
	}
	pc.success(path, control, networkTime(res, time.Since(start)), 0)
	return json.RawMessage(data), nil
}

type Entry struct {
	connectionInfo
	Alias      string      `json:"alias"`
	NodeID     string      `json:"node_id"`
	Online     bool        `json:"online"`
	OS         string      `json:"os,omitempty"`
	Arch       string      `json:"arch,omitempty"`
	Display    bool        `json:"has_display"`
	Connection string      `json:"connection"`
	LANAddr    string      `json:"lan_addr,omitempty"`
	MeshIP     string      `json:"mesh_ip,omitempty"`
	Latency    int64       `json:"latency_ms"`
	Status     *peerStatus `json:"status,omitempty"`
	Error      string      `json:"error_code,omitempty"`
}

func (e *Engine) listHosts(ctx context.Context, source string, ping bool) ([]Entry, error) {
	local, err := e.localStatus()
	if err == protocol.ErrEncoding {
		return nil, err
	}
	if err != nil {
		return nil, errors.New("ERR_STATUS")
	}
	hosts := e.store.Hosts()
	out := make([]Entry, 1+len(hosts))
	out[0] = Entry{
		Alias:      "local",
		NodeID:     local.NodeID,
		Online:     true,
		OS:         local.OS,
		Arch:       local.Arch,
		Display:    local.Display,
		Connection: "local",
		Status:     &local.peerStatus,
	}
	var group sync.WaitGroup
	slots := make(chan struct{}, 16)
	for i, h := range hosts {
		item := &out[i+1]
		item.Alias = h.Alias
		item.NodeID = h.NodeID
		if source == "ui" && e.lan == nil {
			item.LANAddr, item.MeshIP = h.LANAddr, h.MeshIP
		}
		if !ping {
			continue
		}
		select {
		case <-ctx.Done():
			group.Wait()
			return nil, protocol.ErrCancelled
		case slots <- struct{}{}:
		}
		group.Go(func() {
			defer func() { <-slots }()
			start := time.Now()
			v, mode, err := e.remoteStatus(ctx, h)
			item.Latency = time.Since(start).Milliseconds()
			if err != nil {
				item.Error = err.Error()
			} else {
				item.Online = true
				item.OS = v.OS
				item.Arch = v.Arch
				item.Display = v.Display
				item.connectionInfo = v.connectionInfo
				item.Status = &v.peerStatus
				item.Connection = mode
			}
			e.log.Record(audit.DirectionOutbound, source, h.NodeID, "host_status", time.Since(start), item.Error)
		})
	}
	group.Wait()
	return out, nil
}

type result = map[string]any

func (e *Engine) settingsPayload() result {
	c := e.store.Settings()
	inbound := e.InboundStatus()
	if e.lan != nil {
		return result{
			"active_sessions":     inbound.ActiveSessions,
			"inbound_peers":       inbound.Peers,
			"node_id":             c.NodeID,
			"name":                c.Name,
			"listen_addr":         e.addr,
			"configured_listen":   c.ListenAddr,
			"easytier_configured": c.EasyTierEnabled,
			"easytier_enabled":    false,
			"easytier_connected":  false,
			"lan_only":            true,
		}
	}
	payload := result{
		"active_sessions":    inbound.ActiveSessions,
		"inbound_peers":      inbound.Peers,
		"restart_required":   c.ListenAddr != e.boundConfig,
		"default_relays":     config.DefaultRelayPeers,
		"node_id":            c.NodeID,
		"name":               c.Name,
		"listen_addr":        e.addr,
		"configured_listen":  c.ListenAddr,
		"easytier_enabled":   c.EasyTierEnabled,
		"easytier_connected": e.mesh != nil && e.mesh.Connected(),
		"mesh_name":          c.MeshName,
		"mesh_secret_set":    c.MeshSecret != "",
		"mesh_ip":            c.MeshIP(),
		"relay_peers":        c.RelayPeers,
		"theme":              c.Theme,
		"close_behavior":     c.CloseBehavior,
		"tray_supported":     e.traySupported != nil && e.traySupported(),
	}
	if !transport.BuildPolicy.Allows(mesh) {
		payload["easytier_configured"] = c.EasyTierEnabled
		payload["easytier_enabled"] = false
		payload["mesh_ip"] = ""
	}
	return payload
}

func (e *Engine) resolveHost(name string) (config.Host, bool, error) {
	if name == "" || name == "local" {
		return config.Host{}, true, nil
	}
	h, ok := e.store.Find(name)
	if !ok {
		return config.Host{}, false, errors.New("ERR_UNKNOWN_HOST")
	}
	return h, false, nil
}

func extractHostField(raw json.RawMessage) string {
	var probe struct {
		Host string `json:"host"`
	}
	_ = json.Unmarshal(raw, &probe)
	return probe.Host
}

func peerArgs(action string, raw json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return raw
	}
	// A foreground launch requires an explicit destination on both sides.
	// Bind it to the receiving node without leaking the controller's alias.
	if action == "process_start" && m["foreground"] != nil && m["host"] != nil {
		if _, err := protocol.ParseObject(raw); err != nil {
			return nil
		}
		m["host"] = json.RawMessage(`"local"`)
	} else {
		delete(m, "host")
	}
	b, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return b
}

func (e *Engine) dispatch(ctx context.Context, source, action string, data json.RawMessage) (v any, err error) {
	if ep := e.endpoint; ep != nil && ep.allowLocal != nil {
		if source != "cli" || !ep.allowLocal(action) {
			return nil, protocol.ErrUnavailable
		}
		if !e.beginTransfer() {
			return nil, protocol.ErrBusy
		}
		defer e.transfers.Done()
	}
	// The desktop's own passive refreshes must not keep its update
	// waiting forever. User operations and remote calls still count.
	passive := source == "ui" && (action == "settings" || action == "integration_status" || action == "audit_query")
	if !passive {
		if !e.admitRequest() {
			return nil, protocol.ErrBusy
		}
		defer e.finishRequest()
	}
	start := time.Now()
	var trace *statusdiag.Trace
	if action == "host_status" && source == "mcp" {
		trace = statusdiag.From(ctx)
		if trace == nil {
			ctx, trace = statusdiag.Begin(ctx, "named")
		}
		defer trace.Mark("dispatch_return")
	}
	if business(action) {
		if !e.enter() {
			e.log.Record(audit.DirectionLocal, source, "local", action, time.Since(start), protocol.ErrBusy.Error())
			return nil, protocol.ErrBusy
		}
		defer e.leave()
	}
	direction, hostID := audit.DirectionLocal, "local"
	defer func() {
		// Successful local UI reads are frequent and carry no state change.
		if source == "ui" && err == nil && direction == audit.DirectionLocal &&
			(action == "settings" || action == "integration_status" || action == "audit_query") {
			return
		}
		code := ""
		if err != nil {
			code = err.Error()
		} else if response, ok := v.(setup.Response); ok {
			// The setup response keeps per-client outcomes, including partial
			// failures. Never log a path, user setting or raw filesystem error.
			for _, result := range response.Results {
				if result.Error != "" {
					code = "ERR_SETUP_FAILED"
					if source == "ui" {
						code = result.Error
					}
					break
				}
			}
		}
		e.log.RecordTimed(trace, direction, source, hostID, action, time.Since(start), code)
	}()

	if ports.StatusOnly(e.native) {
		if action == "exec" {
			if len(e.execPeers) == 0 || e.lan == nil || (source != "cli" && source != "mcp") {
				return nil, protocol.ErrUnavailable
			}
			v, hostID, err = e.execLAN(ctx, data)
			if hostID != "" {
				direction = audit.DirectionOutbound
			} else {
				hostID = "local"
			}
			return v, err
		}
		if action == "fs_transfer" {
			if e.files == nil || e.lan == nil || (source != "cli" && source != "mcp") {
				return nil, protocol.ErrUnavailable
			}
		} else if !slices.Contains(protocol.StatusMethods(), action) || source == "mcp" && !mcp.StatusAllowed(action) {
			return nil, protocol.ErrUnavailable
		}
	}

	if NativeOnly && strings.HasPrefix(action, "invite_") {
		if source != "cli" || e.invites == nil {
			return nil, protocol.ErrUnavailable
		}
		if action == "invite_redeem" || action == "invite_recover" || action == "invite_status" {
			direction = audit.DirectionOutbound
		}
		v, hostID, err = e.invites.local(ctx, action, data)
		return v, err
	}

	// A dedicated invitation process cannot dispatch through the ordinary
	// host table, even if an older record has the same pin or address.
	if NativeOnly && e.endpoint != nil {
		if source != "cli" {
			return nil, protocol.ErrUnavailable
		}
		switch action {
		case "shutdown", "reset_token", "audit_query", "audit_export":
		case "host_status":
			if err := decodeStrict(data, &struct{}{}); err != nil {
				return nil, protocol.ErrParams
			}
			return e.localStatus()
		default:
			return nil, protocol.ErrUnavailable
		}
	}

	// Validate the original object before peerArgs can collapse duplicate
	// fields or strip an invalid host selector.
	if action == "gui_ocr" {
		if _, ok := protocol.ParseGUIOCR(data); !ok {
			return nil, protocol.ErrParams
		}
	}

	// Route remote-capable business actions when "host" targets a remote node.
	if isRemoteCallable(action) {
		target := extractHostField(data)
		h, isLocal, rerr := e.resolveHost(target)
		if rerr != nil {
			return nil, rerr
		}
		if !isLocal {
			direction, hostID = audit.DirectionOutbound, h.NodeID
			if action == "host_status" {
				probeStart := time.Now()
				st, path, serr := e.probeStatus(ctx, h, source == "mcp")
				if serr == nil {
					elapsed := time.Since(probeStart).Milliseconds()
					st.Connection, st.Latency = path, &elapsed
				}
				return st, serr
			}
			body := peerArgs(action, data)
			if body == nil {
				return nil, protocol.ErrParams
			}
			reply, err := e.callRemoteRPC(ctx, h, action, body)
			if e.showWindow != nil && e.remoteTerminal(h, action, body, reply, err) && err == nil {
				e.succeeded(h.NodeID, action, reply)
			}
			return reply, localapi.InputOutcome(err, action, body)
		}
		if action == "gui_snapshot" || action == "gui_act" || action == "gui_wait" {
			switch source {
			case "mcp", "cli", "ui":
				ctx = withSnapshotScope(ctx, "local:"+source)
			}
		}
		return e.executeLocal(ctx, action, data)
	}

	switch action {
	case "hosts_list":
		var a struct {
			Ping bool `json:"ping"`
		}
		if err := decodeStrict(data, &a); err != nil {
			return nil, err
		}
		return e.listHosts(ctx, source, a.Ping)

	case "window_show":
		return e.windowShow(ctx, source, data)
	case "mesh_credentials", "hosts_update":
		return e.desktopAction(source, action, data)

	case "hosts_add":
		if e.lan != nil {
			return e.pairLAN(ctx, source, data)
		}
		var a struct {
			Code       string `json:"code"`
			Alias      string `json:"alias"`
			Addr       string `json:"addr"`
			Token      string `json:"token"`
			FP         string `json:"fp"`
			MeshName   string `json:"mesh_name"`
			MeshSecret string `json:"mesh_secret"`
			MeshIP     string `json:"mesh_ip"`
		}
		if err := decodeStrict(data, &a); err != nil {
			return nil, err
		}
		if a.Code != "" {
			h, err := e.store.AddCode(a.Code, a.Alias)
			if err != nil {
				return nil, config.ErrInvalid
			}
			e.evictPeer(h.NodeID)
			e.primeHost(h)
			return result{"node_id": h.NodeID, "alias": h.Alias, "lan_addr": h.LANAddr, "mesh_ip": h.MeshIP}, nil
		}
		if a.Addr == "" || a.Token == "" {
			return nil, protocol.ErrParams
		}
		fp := a.FP
		alias := a.Alias
		if fp == "" {
			if NativeOnly {
				return nil, protocol.ErrParams
			}
			var st Status
			var err error
			fp, st, err = e.probeTOFU(ctx, a.Addr, a.Token)
			if err != nil {
				return nil, err
			}
			if alias == "" {
				alias = st.Name
			}
		}
		if alias == "" {
			alias = "oct-" + fp[:min(12, len(fp))]
		}
		h, err := e.store.AddManual(config.Host{
			Alias:      alias,
			NodeID:     fp,
			LANAddr:    a.Addr,
			Token:      a.Token,
			MeshName:   a.MeshName,
			MeshSecret: a.MeshSecret,
			MeshIP:     a.MeshIP,
		}, a.Alias)
		if err != nil {
			return nil, config.ErrInvalid
		}
		e.primeHost(h)
		return result{"node_id": h.NodeID, "alias": h.Alias, "lan_addr": h.LANAddr, "mesh_ip": h.MeshIP}, nil

	case "hosts_delete":
		var a struct {
			ID    string `json:"node_id"`
			Alias string `json:"alias"`
			Host  string `json:"host"`
		}
		if err := decodeStrict(data, &a); err != nil {
			return nil, err
		}
		target := a.ID
		if target == "" {
			target = a.Alias
		}
		if target == "" {
			target = a.Host
		}
		if target == "" {
			return nil, protocol.ErrParams
		}
		removed, err := e.store.Delete(target)
		if err != nil {
			return nil, errors.New("ERR_HOST_DELETE")
		}
		e.evictPeer(removed.NodeID)
		e.mu.Lock()
		for id := range e.activity.remotePTY {
			if id[0] == removed.NodeID && e.activity.remotePTY[id].registration == removed.Registration {
				delete(e.activity.remotePTY, id)
			}
		}
		e.mu.Unlock()
		return result{"ok": true, "node_id": removed.NodeID, "alias": removed.Alias}, nil

	case "connection_code":
		if err := decodeStrict(data, &struct{}{}); err != nil {
			return nil, err
		}
		c := e.store.Settings()
		if e.lan != nil || !transport.BuildPolicy.Allows(mesh) {
			return result{"code": c.LANCode(e.addr), "node_id": c.NodeID, "lan_addr": e.addr}, nil
		}
		return result{"code": c.Code(e.addr), "node_id": c.NodeID, "lan_addr": e.addr, "mesh_ip": c.MeshIP()}, nil

	case "reset_token":
		if err := decodeStrict(data, &struct{}{}); err != nil {
			return nil, err
		}
		if err := e.resetToken(); err != nil {
			if NativeOnly && e.endpoint != nil {
				// A failed directory sync can leave a new generation on
				// disk. Retire the old grants until the next locked open.
				e.invites.Close()
				return nil, protocol.ErrOutcomeUnknown
			}
			return nil, config.ErrInvalid
		}
		return result{"ok": true}, nil

	case "settings":
		if err := decodeStrict(data, &struct{}{}); err != nil {
			return nil, err
		}
		if source == "ui" && e.showWindow != nil {
			e.refreshTerminals(time.Now())
		}
		return e.settingsPayload(), nil

	case "settings_update":
		var a struct {
			Name            *string  `json:"name"`
			ListenAddr      *string  `json:"listen_addr"`
			EasyTierEnabled *bool    `json:"easytier_enabled"`
			MeshName        *string  `json:"mesh_name"`
			MeshSecret      *string  `json:"mesh_secret"`
			RelayPeers      []string `json:"relay_peers"`
			CloseBehavior   *string  `json:"close_behavior"`
			Theme           *string  `json:"theme"`
		}
		if err := decodeStrict(data, &a); err != nil {
			return nil, err
		}
		if a.Name == nil && a.ListenAddr == nil && a.EasyTierEnabled == nil && a.MeshName == nil && a.MeshSecret == nil && a.RelayPeers == nil && a.Theme == nil && a.CloseBehavior == nil {
			return nil, protocol.ErrParams
		}
		before := e.store.Settings()
		if err := e.store.Update(func(c *config.Settings) {
			if a.Name != nil {
				c.Name = *a.Name
			}
			if a.ListenAddr != nil {
				c.ListenAddr = *a.ListenAddr
			}
			if a.EasyTierEnabled != nil {
				c.EasyTierEnabled = *a.EasyTierEnabled
			}
			if a.MeshName != nil {
				c.MeshName = *a.MeshName
			}
			if a.MeshSecret != nil {
				c.MeshSecret = *a.MeshSecret
			}
			if a.RelayPeers != nil {
				c.RelayPeers = a.RelayPeers
			}
			if a.CloseBehavior != nil {
				c.CloseBehavior = *a.CloseBehavior
			}
			if a.Theme != nil {
				c.Theme = *a.Theme
			}
		}); err != nil {
			return nil, config.ErrInvalid
		}
		after := e.store.Settings()
		if e.mesh != nil && (before.EasyTierEnabled != after.EasyTierEnabled || before.MeshName != after.MeshName || before.MeshSecret != after.MeshSecret || before.Name != after.Name || !stringSlicesEqual(before.RelayPeers, after.RelayPeers)) {
			e.mesh.Start(after.EasyTierEnabled, transport.MeshConfig{
				Hostname:   after.Name,
				MeshName:   after.MeshName,
				MeshSecret: after.MeshSecret,
				IPv4:       after.MeshIP(),
				RelayPeers: after.RelayPeers,
			})
			e.clearPeerPools()
		}
		return e.settingsPayload(), nil

	case "fs_transfer":
		res, destHost, err := e.handleFSTransfer(ctx, data)
		if destHost != "" {
			direction, hostID = audit.DirectionOutbound, destHost
			if err == nil {
				e.succeeded(destHost, action, nil)
			}
		}
		return res, err

	case "tunnel_open":
		res, targetID, err := e.handleTunnelOpen(ctx, data)
		if targetID != "" {
			direction, hostID = audit.DirectionOutbound, targetID
		}
		return res, err

	case "tunnel_list":
		if err := decodeStrict(data, &struct{}{}); err != nil {
			return nil, err
		}
		return e.handleTunnelList(), nil

	case "tunnel_close":
		return e.handleTunnelClose(data)

	case "audit_query":
		var a audit.Filter
		if err := decodeStrict(data, &a); err != nil {
			return nil, err
		}
		if h, ok := e.store.Find(a.Host); ok {
			a.Host = h.NodeID
		}
		events, err := e.log.Query(a)
		if err != nil {
			return nil, errors.New("ERR_AUDIT_QUERY")
		}
		return events, nil

	case "audit_export":
		var a struct {
			audit.Filter
			Format string `json:"format"`
		}
		if err := decodeStrict(data, &a); err != nil {
			return nil, err
		}
		if h, ok := e.store.Find(a.Host); ok {
			a.Host = h.NodeID
		}
		text, err := e.log.Export(a.Filter, a.Format)
		if err != nil {
			return nil, errors.New("ERR_AUDIT_EXPORT")
		}
		return result{"format": a.Format, "content": text}, nil

	case "integration_status":
		var args map[string]any
		if err := decodeStrict(data, &args); err != nil {
			return nil, err
		}
		locale := ports.SystemLocale(e.native)
		if len(args) != 0 {
			value, _ := args["locale"].(string)
			if len(args) != 1 || (value != "zh-CN" && value != "en-US") {
				return nil, protocol.ErrParams
			}
			locale = value
		}
		m, err := setup.CurrentFor(e.native)
		if err != nil {
			return nil, config.ErrInvalid
		}
		m.InstanceDir = e.setupInstanceDir()
		m.Locale = locale
		return m.Status(localapi.MCPURL(ctx)), nil
	case "setup_apply", "setup_remove":
		var req setup.Request
		if action == "setup_remove" {
			var arg struct {
				Agent string `json:"agent"`
			}
			if err := decodeStrict(data, &arg); err != nil {
				return nil, err
			}
			req.Agent = arg.Agent
		} else if err := decodeStrict(data, &req); err != nil {
			return nil, err
		}
		m, err := setup.CurrentFor(e.native)
		if err != nil {
			return nil, config.ErrInvalid
		}
		m.InstanceDir = e.setupInstanceDir()
		m.RequireDetected = source == "ui"
		return m.Change(req, action == "setup_remove")

	case "shutdown":
		if err := decodeStrict(data, &struct{}{}); err != nil {
			return nil, err
		}
		return result{"ok": true}, nil

	default:
		return nil, errors.New("ERR_UNKNOWN_METHOD")
	}
}

func (e *Engine) executeLocal(ctx context.Context, action string, data json.RawMessage) (any, error) {
	switch action {
	case "host_status":
		v, err := e.localStatus()
		if err == protocol.ErrEncoding {
			return nil, err
		}
		if err != nil {
			return nil, errors.New("ERR_STATUS")
		}
		return v, nil
	case "exec":
		return e.handleExec(ctx, data)
	case "fs_list":
		return e.handleFSList(data)
	case "fs_read":
		return e.handleFSRead(data)
	case "fs_write":
		return e.handleFSWrite(data)
	case "log_tail":
		return e.handleLogTail(data)
	case "process_list":
		return e.handleProcessList(data)
	case "process_start":
		return e.handleProcessStart(ctx, data)
	case "process_kill":
		return e.handleProcessKill(data)
	case "pty_open":
		return e.handlePTYOpen(data)
	case "pty_io":
		return e.handlePTYIO(ctx, data)
	case "pty_close":
		return e.handlePTYClose(data)
	case "gui_windows":
		return e.handleGUIWindows(ctx, data)
	case "gui_snapshot":
		return e.handleGUISnapshot(ctx, data)
	case "gui_ocr":
		return e.handleGUIOCR(ctx, data)
	case "gui_capture":
		return e.handleGUICapture(ctx, data)
	case "gui_wait":
		return e.handleGUIWait(ctx, data)
	case "gui_act":
		return e.handleGUIAct(ctx, data)
	default:
		return nil, errors.New("ERR_UNKNOWN_METHOD")
	}
}

func (e *Engine) evictPeer(nodeID string) {
	e.mu.Lock()
	if c, ok := e.cache[nodeID]; ok {
		c.closeIdle()
		delete(e.cache, nodeID)
	}
	var drop []*activeTunnel
	for id, t := range e.tunnels {
		if t.hostID == nodeID {
			drop = append(drop, t)
			delete(e.tunnels, id)
		}
	}
	e.mu.Unlock()
	for _, t := range drop {
		t.close()
	}
}

func (e *Engine) setupInstanceDir() string {
	dir := filepath.Clean(e.dir)
	if dir == "" || !filepath.IsAbs(dir) {
		return ""
	}
	if def, err := config.DefaultHome(); err == nil {
		if runtime.GOOS == "windows" && strings.EqualFold(dir, def) || dir == def {
			return ""
		}
	}
	return dir
}

func decodeStrict(data json.RawMessage, dst any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		data = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return protocol.ErrParams
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return protocol.ErrParams
	}
	return nil
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
