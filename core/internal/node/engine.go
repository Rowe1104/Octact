// Package node owns a v2 inventory service. Only a status probe crosses the
// peer boundary. The management dispatcher is exclusive to the local API.
package node

import (
	"bytes"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"sync"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/localapi"
)

type Native interface {
	config.Files
	Desktop() string
	Overview(string) (uint64, uint64, uint64, uint64, error)
}

type Engine struct {
	native    Native
	dir       string
	version   string
	store     *config.Store
	log       *audit.Journal
	api       *localapi.Server
	server    *http.Server
	addr      string
	mu        sync.Mutex
	sockets   map[net.Conn]struct{}
	cache     map[string]client
	lifecycle sync.Mutex
	cancel    context.CancelFunc
	done      chan struct{}
	closeErr  error
}

func New(native Native, dir, version string) *Engine {
	return &Engine{native: native, dir: dir, version: version, done: make(chan struct{}), log: audit.NewJournal(dir), sockets: make(map[net.Conn]struct{}), cache: make(map[string]client)}
}

func listen(addr string) (net.Listener, error) {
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
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if ok && n.IP.IsPrivate() && n.IP.To4() != nil {
				return net.JoinHostPort(n.IP.String(), port)
			}
		}
	}
	return net.JoinHostPort("127.0.0.1", port)
}

func (e *Engine) Start(parent context.Context) error {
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
	if s.Settings().EasyTierEnabled {
		s.Close()
		return errors.New("ERR_OVERLAY_UNAVAILABLE")
	}
	ln, err := listen(s.Settings().ListenAddr)
	if err != nil {
		s.Close()
		return err
	}
	e.store = s
	e.addr = ln.Addr().String()
	if bound, ok := ln.Addr().(*net.TCPAddr); ok && bound.IP.IsUnspecified() {
		// Prefer a private interface over a wildcard in the invitation.
		e.addr = advertise(bound)
	}
	ctx, cancel := context.WithCancel(parent)
	e.server = &http.Server{Handler: http.HandlerFunc(e.probe), ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192, ConnState: e.track, BaseContext: func(net.Listener) context.Context { return ctx }}
	e.api, err = localapi.Start(ctx, e.native, e.dir, e.dispatch, cancel)
	if err != nil {
		cancel()
		ln.Close()
		s.Close()
		return err
	}
	e.cancel = cancel
	listener := tls.NewListener(ln, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{s.Certificate()}})
	served := make(chan struct{})
	go func() {
		defer close(served)
		if !errors.Is(e.server.Serve(listener), http.ErrServerClosed) {
			cancel()
		}
	}()
	go func() {
		<-ctx.Done()
		deadline, stop := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer stop()
		a := e.server.Close()
		<-served
		b := e.api.Close(deadline)
		e.mu.Lock()
		for _, c := range e.cache {
			c.tr.CloseIdleConnections()
		}
		e.mu.Unlock()
		e.closeErr = errors.Join(a, b, s.Close())
		close(e.done)
	}()
	return nil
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
func (e *Engine) track(c net.Conn, state http.ConnState) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch state {
	case http.StateNew:
		e.sockets[c] = struct{}{}
	case http.StateClosed, http.StateHijacked:
		delete(e.sockets, c)
	}
}
func (e *Engine) reset() error {
	if err := e.store.Update(func(c *config.Settings) { c.Token = config.Secret() }); err != nil {
		return err
	}
	e.mu.Lock()
	sockets := make([]net.Conn, 0, len(e.sockets))
	for c := range e.sockets {
		sockets = append(sockets, c)
	}
	e.mu.Unlock()
	for _, c := range sockets {
		_ = c.Close()
	}
	return nil
}

type Status struct {
	NodeID    string `json:"node_id"`
	Name      string `json:"name"`
	Hostname  string `json:"hostname"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	Display   bool   `json:"has_display"`
	Shell     string `json:"default_shell"`
	Version   string `json:"version"`
	CPUs      int    `json:"cpu_count"`
	Memory    uint64 `json:"memory_bytes"`
	Available uint64 `json:"available_memory_bytes"`
	Disk      uint64 `json:"disk_bytes"`
	Free      uint64 `json:"disk_free_bytes"`
	Active    int    `json:"active_sessions"`
}

func (e *Engine) status() (Status, error) {
	c := e.store.Settings()
	e.mu.Lock()
	active := len(e.sockets)
	e.mu.Unlock()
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
	return Status{c.NodeID, c.Name, hostname, runtime.GOOS, runtime.GOARCH, e.native.Desktop() != "headless", shell, e.version, runtime.NumCPU(), mem, avail, disk, free, active}, nil
}
func (e *Engine) probe(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	code := "ERR_AUTH"
	defer func() {
		e.log.Record(audit.DirectionInbound, "remote:unknown", "local", "host_status", time.Since(start), code)
	}()
	if r.Method != "GET" || r.URL.Path != "/v2/status" || r.URL.RawQuery != "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+e.store.Settings().Token)) != 1 {
		w.Header().Set("Connection", "close")
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	v, err := e.status()
	if err != nil {
		code = "ERR_STATUS"
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	code = ""
	if json.NewEncoder(w).Encode(v) != nil {
		code = "ERR_IO"
	}
}

type client struct {
	addr string
	tr   *http.Transport
}

func (e *Engine) transport(h config.Host) *http.Transport {
	e.mu.Lock()
	defer e.mu.Unlock()
	if old, ok := e.cache[h.NodeID]; ok {
		if old.addr == h.LANAddr {
			return old.tr
		}
		old.tr.CloseIdleConnections()
	}
	pin := h.NodeID
	tr := &http.Transport{MaxIdleConnsPerHost: 2, IdleConnTimeout: 20 * time.Second, MaxResponseHeaderBytes: 8192, DisableCompression: true, TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS13,
		// The connection code pins the self-signed leaf, independent of DNS.
		InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) != 1 {
				return errAuth
			}
			leaf := cs.PeerCertificates[0]
			now := time.Now()
			if config.NodeID(leaf.Raw) != pin || now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) || leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) != nil {
				return errAuth
			}
			return nil
		},
	}}
	e.cache[h.NodeID] = client{h.LANAddr, tr}
	return tr
}

var errAuth = errors.New("ERR_AUTH")
var errOffline = errors.New("ERR_NODE_UNREACHABLE")

func (e *Engine) remote(parent context.Context, h config.Host) (Status, error) {
	ctx, cancel := context.WithTimeout(parent, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "https://"+h.LANAddr+"/v2/status", nil)
	if err != nil || req.URL.Host != h.LANAddr || req.URL.User != nil {
		return Status{}, errOffline
	}
	req.Header.Set("Authorization", "Bearer "+h.Token)
	res, err := e.transport(h).RoundTrip(req)
	if errors.Is(err, errAuth) {
		return Status{}, errAuth
	}
	if err != nil {
		return Status{}, errOffline
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return Status{}, errAuth
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 8192))
	var status Status
	if err != nil || len(data) >= 8192 || res.StatusCode != 200 || json.Unmarshal(data, &status) != nil || status.NodeID != h.NodeID {
		return Status{}, errOffline
	}
	return status, nil
}

type Entry struct {
	Alias      string  `json:"alias"`
	NodeID     string  `json:"node_id"`
	Connection string  `json:"connection"`
	Latency    int64   `json:"latency_ms"`
	Status     *Status `json:"status,omitempty"`
	Error      string  `json:"error_code,omitempty"`
}

func (e *Engine) list(ctx context.Context, source string, ping bool) ([]Entry, error) {
	local, err := e.status()
	if err != nil {
		return nil, errors.New("ERR_STATUS")
	}
	hosts := e.store.Hosts()
	out := make([]Entry, 1+len(hosts))
	out[0] = Entry{Alias: "local", NodeID: local.NodeID, Connection: "local", Status: &local}
	var group sync.WaitGroup
	slots := make(chan struct{}, 16)
	for i, h := range hosts {
		item := &out[i+1]
		item.Alias = h.Alias
		item.NodeID = h.NodeID
		if !ping {
			continue
		}
		select {
		case <-ctx.Done():
			group.Wait()
			return nil, errors.New("ERR_CANCELLED")
		case slots <- struct{}{}:
		}
		group.Go(func() {
			defer func() { <-slots }()
			start := time.Now()
			v, err := e.remote(ctx, h)
			item.Latency = time.Since(start).Milliseconds()
			if err != nil {
				item.Error = err.Error()
			} else {
				item.Status = &v
				item.Connection = "lan"
			}
			e.log.Record(audit.DirectionOutbound, source, h.NodeID, "host_status", time.Since(start), item.Error)
		})
	}
	group.Wait()
	return out, nil
}

type arguments struct {
	audit.Filter
	Alias  string `json:"alias"`
	ID     string `json:"node_id"`
	Ping   bool   `json:"ping"`
	Code   string `json:"code"`
	Name   string `json:"name"`
	Theme  string `json:"theme"`
	Format string `json:"format"`
}
type result = map[string]any

func (e *Engine) dispatch(ctx context.Context, source, action string, data json.RawMessage) (v any, err error) {
	start := time.Now()
	direction, host := audit.DirectionLocal, "local"
	defer func() {
		code := ""
		if err != nil {
			code = err.Error()
		}
		e.log.Record(direction, source, host, action, time.Since(start), code)
	}()
	var a arguments
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	invalid := errors.New("ERR_INVALID_PARAMS")
	if decoder.Decode(&a) != nil {
		return nil, invalid
	}
	switch action {
	case "host_status":
		if a.Host == "" || a.Host == "local" {
			v, err = e.status()
			if err != nil {
				return nil, errors.New("ERR_STATUS")
			}
			return v, nil
		}
		for _, h := range e.store.Hosts() {
			if h.Alias == a.Host || h.NodeID == a.Host {
				direction, host = audit.DirectionOutbound, h.NodeID
				return e.remote(ctx, h)
			}
		}
		return nil, errors.New("ERR_UNKNOWN_HOST")
	case "hosts_list":
		return e.list(ctx, source, a.Ping)
	case "hosts_add":
		h, err := e.store.AddCode(a.Code, a.Alias)
		if err != nil {
			return nil, config.ErrInvalid
		}
		return result{"node_id": h.NodeID, "alias": h.Alias}, nil
	case "hosts_delete":
		if e.store.Delete(a.ID) != nil {
			return nil, errors.New("ERR_HOST_DELETE")
		}
		e.mu.Lock()
		if c, ok := e.cache[a.ID]; ok {
			c.tr.CloseIdleConnections()
			delete(e.cache, a.ID)
		}
		e.mu.Unlock()
	case "connection_code":
		return result{"code": e.store.Settings().Code(e.addr)}, nil
	case "reset_token":
		if e.reset() != nil {
			return nil, config.ErrInvalid
		}
	case "settings_update":
		if a.Name == "" && a.Theme == "" {
			return nil, invalid
		}
		if e.store.Update(func(c *config.Settings) {
			if a.Name != "" {
				c.Name = a.Name
			}
			if a.Theme != "" {
				c.Theme = a.Theme
			}
		}) != nil {
			return nil, config.ErrInvalid
		}
		fallthrough
	case "settings":
		c := e.store.Settings()
		return result{"node_id": c.NodeID, "name": c.Name, "listen_addr": e.addr, "theme": c.Theme, "mesh_name": c.MeshName, "easytier_enabled": false}, nil
	case "integration_status":
		return result{"mcp_tools": []string{"host_status", "hosts_list"}, "skills_installed": nil}, nil
	case "audit_query":
		v, err = e.log.Query(a.Filter)
		if err != nil {
			return nil, errors.New("ERR_AUDIT_QUERY")
		}
		return v, nil
	case "audit_export":
		text, err := e.log.Export(a.Filter, a.Format)
		if err != nil {
			return nil, errors.New("ERR_AUDIT_EXPORT")
		}
		return result{"format": a.Format, "content": text}, nil
	case "shutdown":
	default:
		return nil, errors.New("ERR_UNKNOWN_METHOD")
	}
	return result{"ok": true}, nil
}
