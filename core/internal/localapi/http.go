// Package localapi provides the v2 loopback control channel. No HTTP proxy,
// cookies, redirects or cross-origin requests participate in this protocol.
package localapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"octact/core/internal/config"
	"octact/core/internal/mcp"
	"octact/core/ports"
)

// ActionError is shared by loopback and authenticated peer responses.
type ActionError struct {
	Code            string `json:"error_code"`
	ActivationStage string `json:"activation_stage,omitempty"`
	ForegroundCheck string `json:"foreground_check,omitempty"`
	PointerReason   string `json:"pointer_reason,omitempty"`
	GUIReason       string `json:"gui_reason,omitempty"`
	InputStatus     string `json:"input_status,omitempty"`
	Guidance        string `json:"guidance,omitempty"`
}

func ErrorResponse(err error) ActionError {
	body := ActionError{Code: err.Error()}
	if detail, ok := err.(interface{ PointerReason() string }); ok {
		body.PointerReason = detail.PointerReason()
	}
	if detail, ok := err.(interface{ ActivationStage() string }); ok {
		body.ActivationStage = detail.ActivationStage()
	}
	if detail, ok := err.(interface{ ForegroundCheck() string }); ok {
		body.ForegroundCheck = detail.ForegroundCheck()
	}
	if detail, ok := err.(interface {
		GUIFeedback() (string, string, string)
	}); ok {
		body.GUIReason, body.InputStatus, body.Guidance = detail.GUIFeedback()
	}
	return body
}

// Bind observations to the original operation. Never use peer-supplied
// guidance or infer a completed wait from a transport deadline.
func (body ActionError) RequestError(action string, args []byte) error {
	err := body.Err()
	if body.GUIReason == "" {
		return err
	}
	var req struct {
		Action, Ref string
		PID         int
		Check       string `json:"foreground_check"`
	}
	if json.Unmarshal(args, &req) != nil {
		return err
	}
	switch body.GUIReason {
	case "wait_timeout", "wait_pid_timeout":
		if action != "gui_wait" || req.Check != "" || (req.PID > 0) != (body.GUIReason == "wait_pid_timeout") {
			return err
		}
	default:
		if action != "gui_act" || req.Action != "type_text" || body.GUIReason == "ref_stale" && req.Ref == "" {
			return err
		}
		if req.Ref != "" && (body.GUIReason == "focus_ambiguous" || body.GUIReason == "focus_missing") {
			return err
		}
	}
	detail := ports.WithGUIReason(err, body.GUIReason)
	if ErrorResponse(detail).InputStatus != body.InputStatus {
		return err
	}
	return detail
}

func (body ActionError) Err() error {
	return ports.WithActivationCheck(ports.WithPointerReason(errors.New(body.Code), body.PointerReason), body.ActivationStage, body.ForegroundCheck)
}

type LANAccess struct {
	LANFiles bool `json:"lan_files,omitempty"`
	LANExec  bool `json:"lan_exec,omitempty"`
}

func (a LANAccess) allows(action string) bool {
	return a.LANFiles && action == "fs_transfer" || a.LANExec && action == "exec"
}

type Runtime struct {
	LANAccess
	Addr  string `json:"addr"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

// A request context propagates disconnects over HTTP but not its deadline.
// Pass a relative budget only for activation, so the receiver can decline
// a synchronous UIA call before dispatch. Older implementations ignore it.
const activationBudgetHeader = "X-Octact-Activation-Budget"

func isActivation(action string, data []byte) bool {
	var a struct {
		Action string `json:"action"`
	}
	return action == "gui_act" && json.Unmarshal(data, &a) == nil && a.Action == "activate"
}

// SetActivationBudget forwards the caller's remaining time on one HTTP hop.
func SetActivationBudget(req *http.Request, action string, data []byte) {
	if d, ok := req.Context().Deadline(); ok && isActivation(action, data) {
		req.Header.Set(activationBudgetHeader, time.Until(d).String())
	}
}

// WithActivationBudget never extends an existing local deadline.
func WithActivationBudget(ctx context.Context, header http.Header, action string, data []byte) (context.Context, context.CancelFunc) {
	values := header.Values(activationBudgetHeader)
	if len(values) == 0 || !isActivation(action, data) {
		return ctx, func() {}
	}
	// A malformed or duplicated budget must not grant additional time.
	var budget time.Duration
	if len(values) == 1 {
		budget, _ = time.ParseDuration(values[0])
	}
	return context.WithTimeout(ctx, budget)
}

type Dispatch func(context.Context, string, string, json.RawMessage) (any, error)

type Server struct {
	http *http.Server
	path string
	done chan struct{}

	// Track only connections that have not yet sent a complete header.
	// A nil map means shutdown has begun, including for racing accepts.
	mu      sync.Mutex
	pending map[net.Conn]struct{}
}

func Start(ctx context.Context, fs config.Files, dir, version string, call Dispatch, stop func()) (*Server, error) {
	return StartWithLANAccess(ctx, fs, dir, version, call, stop, LANAccess{})
}

func StartWithLANAccess(ctx context.Context, fs config.Files, dir, version string, call Dispatch, stop func(), access LANAccess) (*Server, error) {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	rt := Runtime{LANAccess: access, Addr: ln.Addr().String(), Token: config.Secret(), PID: os.Getpid()}
	slots := make(chan struct{}, 16)
	var transfers sync.Map
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		origins := r.Header.Values("Origin")
		if len(origins) > 1 || len(origins) == 1 && origins[0] != "http://"+rt.Addr {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Host != rt.Addr || len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+rt.Token)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			if ports.StatusOnly(fs) {
				_ = json.NewEncoder(w).Encode(ErrorResponse(errors.New("ERR_AUTH")))
			}
			return
		}
		if r.Method != "POST" {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		action, ok := strings.CutPrefix(r.URL.Path, "/v2/")
		if action == "mcp" && ok && r.URL.RawQuery == "" {
			if ports.StatusOnly(fs) {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(ErrorResponse(errors.New("ERR_UNAVAILABLE")))
				return
			}
			if versions := r.Header.Values("MCP-Protocol-Version"); len(versions) > 1 || len(versions) == 1 && versions[0] != mcp.Version {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
			if err != nil {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
				return
			}
			response := mcp.Respond(r.Context(), body, version, func(ctx context.Context, source, name string, args json.RawMessage) (json.RawMessage, error) {
				value, err := call(ctx, source, name, args)
				if err != nil {
					return nil, err
				}
				return json.Marshal(value)
			})
			if len(response) == 0 {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			_, _ = w.Write(response)
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20))
		if !ok || r.URL.RawQuery != "" || strings.Contains(action, "/") || err != nil || !utf8.Valid(data) || !json.Valid(data) || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		source := r.Header.Get("X-Octact-Source")
		// Older raw CLI clients accept arbitrary inline JSON. Require a
		// client that knows this version's stdin-only workflow.
		if nativeOnly && strings.HasPrefix(action, "invite_") && (source != "cli" || len(r.Header.Values("X-Octact-Source")) != 1 ||
			len(r.Header.Values("X-Octact-Invite-API")) != 1 || r.Header.Get("X-Octact-Invite-API") != "1") {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(ErrorResponse(errors.New("ERR_UNAVAILABLE")))
			return
		}
		if (action == "mesh_credentials" || action == "hosts_update" || action == "window_show") && (source != "ui" || len(r.Header.Values("X-Octact-Source")) != 1) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if source != "mcp" && source != "cli" {
			source = "ui"
		}
		if source == "mcp" && (!mcp.Allowed(action) || ports.StatusOnly(fs) && !mcp.StatusAllowed(action) && !access.allows(action)) {
			w.WriteHeader(http.StatusForbidden)
			if ports.StatusOnly(fs) {
				_ = json.NewEncoder(w).Encode(ErrorResponse(errors.New("ERR_UNAVAILABLE")))
			}
			return
		}
		ctx := context.WithValue(r.Context(), urlKey{}, "http://"+rt.Addr+"/v2/mcp")
		if source == "mcp" && action == "fs_transfer" {
			// Only explicit cancellation discards resumable data. Losing a local
			// HTTP writer (including a dying stdio client) is a disconnect.
			if id := r.Header.Get("X-Octact-Cancel"); id != "" {
				if fn, ok := transfers.Load(id); ok {
					fn.(context.CancelCauseFunc)(mcp.ExplicitCancel)
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if id := r.Header.Get("X-Octact-Job"); id != "" {
				var cancel context.CancelCauseFunc
				ctx, cancel = context.WithCancelCause(ctx)
				defer cancel(nil)
				if _, dup := transfers.LoadOrStore(id, cancel); dup {
					w.WriteHeader(409)
					return
				}
				defer transfers.Delete(id)
			}
		}
		ctx, done := WithActivationBudget(ctx, r.Header, action, data)
		defer done()
		v, err := call(ctx, source, action, data)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(ErrorResponse(err))
			return
		}
		_ = json.NewEncoder(w).Encode(v)
		if action == "shutdown" {
			_ = http.NewResponseController(w).Flush()
			stop()
		}
	})
	srv := &Server{
		http: &http.Server{
			Handler:           handler,
			BaseContext:       func(net.Listener) context.Context { return ctx },
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    16384,
		},
		path:    filepath.Join(dir, "runtime.json"),
		done:    make(chan struct{}),
		pending: make(map[net.Conn]struct{}),
	}
	srv.http.ConnState = srv.trackPending
	data, _ := json.Marshal(runtimeRecord{Runtime: rt, NativeOnly: nativeOnly})
	if e = ports.SaveState(fs, srv.path, data); e != nil {
		ln.Close()
		return nil, e
	}
	go func() {
		defer close(srv.done)
		if e := srv.http.Serve(ln); !errors.Is(e, http.ErrServerClosed) {
			stop()
		}
	}()
	return srv, nil
}

func (s *Server) trackPending(c net.Conn, state http.ConnState) {
	s.mu.Lock()
	switch state {
	case http.StateNew:
		if s.pending == nil {
			s.mu.Unlock()
			_ = c.Close()
			return
		}
		s.pending[c] = struct{}{}
	case http.StateActive, http.StateClosed:
		delete(s.pending, c)
	}
	s.mu.Unlock()
}

func (s *Server) Close(ctx context.Context) error {
	// net/http gives StateNew sockets five seconds before treating them as
	// idle. That exceeds the node's shutdown budget. Close unused dials now
	// and let Shutdown drain active handlers, including the shutdown reply.
	s.mu.Lock()
	pending := s.pending
	s.pending = nil
	s.mu.Unlock()
	for c := range pending {
		_ = c.Close()
	}
	err := s.http.Shutdown(ctx)
	if err != nil {
		_ = s.http.Close()
	}
	<-s.done
	removeErr := os.Remove(s.path)
	if errors.Is(removeErr, os.ErrNotExist) {
		removeErr = nil
	}
	return errors.Join(err, removeErr)
}

// The build marker belongs to the on-disk record, not the set of actions
// a local client can request. Legacy writers omit it.
type runtimeRecord struct {
	Runtime
	NativeOnly bool `json:"native_only,omitempty"`
}

func Client(fs config.Files, dir string) (Runtime, error) {
	var r runtimeRecord
	path := filepath.Join(dir, "runtime.json")
	if _, e := os.Lstat(path); e != nil {
		return Runtime{}, e
	}
	if e := fs.CheckFile(path); e != nil {
		return Runtime{}, e
	}
	b, e := os.ReadFile(path)
	if e != nil || len(b) > 4096 || json.Unmarshal(b, &r) != nil || !config.ValidSecret(r.Token) {
		return Runtime{}, config.ErrInvalid
	}
	// Recheck on every reload so a restart cannot silently switch stacks.
	if nativeOnly && !r.NativeOnly {
		return Runtime{}, errors.New("ERR_UNAVAILABLE")
	}
	ap, e := netip.ParseAddrPort(r.Addr)
	if e != nil || !ap.Addr().IsLoopback() || ap.Port() == 0 {
		return Runtime{}, config.ErrInvalid
	}
	return r.Runtime, nil
}

// InputOutcome supplies conservative guidance for lost replies and old
// targets. A bare error code cannot identify a UIA branch or prove no send.
func InputOutcome(err error, action string, args []byte) error {
	if err == nil || action != "gui_act" {
		return err
	}
	if _, ok := err.(interface {
		GUIFeedback() (string, string, string)
	}); ok {
		return err
	}
	var req struct{ Action string }
	if json.Unmarshal(args, &req) == nil && req.Action == "type_text" {
		return ports.WithGUIReason(err, "input_unknown")
	}
	return err
}

func (r Runtime) Call(ctx context.Context, source, action string, args json.RawMessage) (reply json.RawMessage, err error) {
	defer func() { err = InputOutcome(err, action, args) }()
	if r.LANExec && action == "exec" && len(args) != 0 {
		// Reject malformed input before acquiring a connection. Otherwise an
		// empty HTTP 400 could look like a lost command receipt.
		if !utf8.Valid(args) || !json.Valid(args) || !bytes.HasPrefix(bytes.TrimSpace(args), []byte("{")) {
			return nil, errors.New("ERR_INVALID_PARAMS")
		}
	}
	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage("{}")
	}
	req, e := http.NewRequestWithContext(ctx, "POST", "http://"+r.Addr+"/v2/"+action, bytes.NewReader(args))
	if e != nil {
		return nil, e
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.Token)
	req.Header.Set("X-Octact-Source", source)
	var acquired atomic.Bool
	var unknown error
	if nativeOnly && strings.HasPrefix(action, "invite_") {
		if !utf8.Valid(args) || !json.Valid(args) || !bytes.HasPrefix(bytes.TrimSpace(args), []byte("{")) {
			return nil, errors.New("ERR_INVALID_PARAMS")
		}
		req.Header.Set("X-Octact-Invite-API", "1")
		if action != "invite_status" {
			unknown = errors.New("ERR_OUTCOME_UNKNOWN")
		}
	} else if isActivation(action, args) {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, ports.GUIError("ERR_TIMEOUT")
		}
		if ctx.Err() != nil {
			return nil, ports.GUIError("ERR_CANCELLED")
		}
		SetActivationBudget(req, action, args)
		unknown = ports.GUIError("ERR_OUTCOME_UNKNOWN")
	} else if r.allows(action) {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, errors.New("ERR_TIMEOUT")
		}
		if ctx.Err() != nil {
			return nil, mcp.ExplicitCancel
		}
		// A lost local reply can hide a completed transfer or command.
		unknown = errors.New("ERR_OUTCOME_UNKNOWN")
	}
	if action == "fs_transfer" && source == "mcp" {
		if ctx.Err() != nil {
			return nil, mcp.ExplicitCancel
		}
		// Keep the original request alive just long enough to forward an
		// explicit cancellation, never the operation itself.
		id := rand.Text()
		req.Header.Set("X-Octact-Job", id)
		life, end := context.WithCancel(context.WithoutCancel(ctx))
		defer end()
		req = req.WithContext(life)
		stop := context.AfterFunc(ctx, func() {
			defer end()
			if context.Cause(ctx) != mcp.ExplicitCancel {
				return
			}
			clean, done := context.WithTimeout(context.Background(), time.Second)
			defer done()
			signal, err := http.NewRequestWithContext(clean, "POST", "http://"+r.Addr+"/v2/fs_transfer", strings.NewReader("{}"))
			if err != nil {
				return
			}
			signal.Header.Set("Content-Type", "application/json")
			signal.Header.Set("Authorization", "Bearer "+r.Token)
			signal.Header.Set("X-Octact-Source", "mcp")
			signal.Header.Set("X-Octact-Cancel", id)
			if resp, _ := loopback.RoundTrip(signal); resp != nil {
				resp.Body.Close()
			}
		})
		defer stop()
	}
	if unknown != nil {
		req.GetBody = nil
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
			GotConn: func(httptrace.GotConnInfo) { acquired.Store(true) },
		}))
	}
	res, e := loopback.RoundTrip(req)
	if e != nil {
		if acquired.Load() {
			return nil, unknown
		}
		return nil, errors.New("ERR_NODE_UNREACHABLE")
	}
	defer res.Body.Close()
	data, e := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if e != nil || !json.Valid(data) {
		if acquired.Load() {
			return nil, unknown
		}
		return nil, errors.New("ERR_LOCAL_API")
	}
	if res.StatusCode != http.StatusOK {
		var body ActionError
		if json.Unmarshal(data, &body) == nil && strings.HasPrefix(body.Code, "ERR_") {
			return nil, body.RequestError(action, args)
		}
		if acquired.Load() {
			return nil, unknown
		}
		return nil, errors.New("ERR_LOCAL_API")
	}
	return data, nil
}

type urlKey struct{}

func MCPURL(ctx context.Context) string {
	url, _ := ctx.Value(urlKey{}).(string)
	return url
}

var loopback = &http.Transport{MaxIdleConnsPerHost: 16, IdleConnTimeout: 30 * time.Second, DisableCompression: true}

// Probe before selecting the stdio backend. Never retry a user operation.
func Running(ctx context.Context, fs config.Files, dir string) (Runtime, bool, error) {
	rt, err := Client(fs, dir)
	if errors.Is(err, os.ErrNotExist) {
		return Runtime{}, false, nil
	}
	if err != nil {
		return Runtime{}, false, err
	}
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err = rt.Call(probe, "mcp", "hosts_list", nil)
	if err != nil && err.Error() == "ERR_NODE_UNREACHABLE" && probe.Err() == nil {
		return Runtime{}, false, nil
	}
	return rt, err == nil, err
}
