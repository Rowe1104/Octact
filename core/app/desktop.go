package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/node"
	p "octact/core/internal/protocol"
	"octact/core/internal/update"
	"octact/core/ports"
)

// Only desktop packages set these at link time. The CLI and headless builds
// neither use native resources nor create a WebView.
var DesktopHash, NativeHash string

func VerifiedResource(name, digest string) ([]byte, error) {
	info, e := os.Lstat(name)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 32<<20 {
		return nil, p.Code("ERR_UNAVAILABLE")
	}
	data, e := os.ReadFile(name)
	if e != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return nil, p.Code("ERR_HASH_MISMATCH")
	}
	return data, nil
}

type Surface interface {
	Run(context.Context, []byte, func(string)) error
	Deliver(string)
	Window(string)
	// ForceQuit requests a real, graceful shutdown, including while hidden.
	// The update installer calls this only after a successful handoff.
	ForceQuit()
	TraySupported() bool
	SetInbound(peers, sessions int)
}

// DesktopConcurrency limits workers that can complete after the surface
// stops admitting requests. Each accepted request produces at most one reply.
const DesktopConcurrency = 16

type document struct {
	prefs      *desktopPreferences
	updates    *update.Manager
	engine     *node.Engine
	nonce      string
	last       uint64
	windowLast uint64
	busy       chan struct{}
	client     localapi.Runtime
	host       ports.Host
	dir        string
	timeout    time.Duration
}

var dragRegion = regexp.MustCompile("^drag:[0-9]{1,5}:[0-9]{1,3}$")
var decimalID = regexp.MustCompile("^[1-9][0-9]{0,15}$")

func (d *document) receive(ctx context.Context, s Surface, line string) {
	if len(line) < 2 || len(line) > 65536 || ctx.Err() != nil {
		return
	}
	m, e := p.ParseStrictJSON([]byte(line[1:]), 65536)
	id, _ := m["id"].(string)
	n, _ := strconv.ParseUint(id, 10, 53)
	if line[0] == 'W' {
		if e != nil || len(m) != 4 || m["nonce"] != d.nonce || m["v"] != json.Number("1") || !decimalID.MatchString(id) || n <= d.windowLast || n > 9007199254740991 {
			return
		}
		d.windowLast = n
		action, _ := m["action"].(string)
		if dragRegion.MatchString(action) || slices.Contains([]string{"minimize", "maximize", "restore", "close", "light", "dark", "locale:zh-CN", "locale:en-US"}, action) {
			s.Window(action)
		}
		return
	}
	if line[0] != 'A' || e != nil || len(m) != 6 || m["authorization"] != "Bearer "+d.client.Token || m["nonce"] != d.nonce || m["v"] != json.Number("1") || !decimalID.MatchString(id) || n <= d.last || n > 9007199254740991 {
		return
	}
	d.last = n
	url, _ := m["url"].(string)
	op, local := strings.CutPrefix(url, "http://"+d.client.Addr+"/v2/")
	updating := slices.Contains([]string{"window:update-status", "window:update-check", "window:update-download", "window:update-cancel", "window:update-install", "window:update-open-dir", "window:open-release"}, url)
	argsObj, ok := m["args"].(p.Object)
	reply := func(result json.RawMessage, err error) {
		env := p.Object{"v": 1, "nonce": d.nonce, "id": id}
		if err != nil {
			env["error"] = p.Object{"code": err.Error()}
		} else {
			env["result"] = result
		}
		b, err := json.Marshal(env)
		if err == nil && ctx.Err() == nil {
			s.Deliver(string(b))
		}
	}
	// The surface can apply backpressure before a job (or synchronous
	// validation reply) is started. Even a refusal gets its own bound reply.
	if gate, ok := s.(interface{ AdmitRequest() bool }); ok && !gate.AdmitRequest() {
		reply(nil, p.ErrBusy)
		return
	}
	if url == "window:clipboard" {
		text, valid := argsObj["text"].(string)
		if !ok || !valid || len(argsObj) != 1 || text == "" || len(text) > 49152 || strings.ContainsRune(text, 0) {
			reply(nil, p.ErrParams)
			return
		}
		// The helper acknowledges only after GTK accepts the write.
		data, _ := json.Marshal(p.Object{"nonce": d.nonce, "id": id, "text": text})
		s.Window("clipboard:" + string(data))
		return
	}
	var approved map[string]bool
	if url == "window:update-install" && len(argsObj) == 1 {
		values, valid := argsObj["peers"].([]any)
		if !valid || len(values) > 512 {
			reply(nil, p.ErrParams)
			return
		}
		approved = map[string]bool{}
		for _, value := range values {
			id, valid := value.(string)
			if !valid || id == "" || len(id) > 256 {
				reply(nil, p.ErrParams)
				return
			}
			approved[id] = true
		}
	}
	if !ok || !(preferenceAction(url) || updating && (len(argsObj) == 0 || approved != nil) || local && op == "mcp" && len(argsObj) == 0 || local && slices.Contains([]string{
		"hosts_list", "host_status", "hosts_add", "hosts_delete", "connection_code", "reset_token",
		"hosts_update", "mesh_credentials", "settings", "settings_update", "audit_query", "audit_export", "integration_status", "setup_apply", "setup_remove", "shutdown",
	}, op)) {
		reply(nil, p.ErrParams)
		return
	}
	select {
	case d.busy <- struct{}{}:
	default:
		reply(nil, p.ErrBusy)
		return
	}
	go func() {
		defer func() { <-d.busy }()
		if preferenceAction(url) {
			if d.prefs == nil {
				reply(nil, p.ErrUnavailable)
				return
			}
			result, err := d.prefs.action(url, argsObj)
			if err != nil {
				reply(nil, err)
				return
			}
			data, err := json.Marshal(result)
			reply(data, err)
			return
		}
		if updating {
			// The job belongs to the desktop lifetime. Only the snapshot reply
			// travels on this request, independent of any network transfer.
			result, err := d.updateAction(ctx, url, approved)
			if err != nil {
				reply(nil, err)
				return
			}
			data, err := json.Marshal(result)
			reply(data, err)
			return
		}
		raw, err := json.Marshal(argsObj)
		if err != nil {
			reply(nil, p.ErrParams)
			return
		}
		limit := d.timeout
		if limit <= 0 {
			limit = 60 * time.Second
		}
		c, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		// The verified document is deliberately offline. Only this native adapter
		// can POST to the authenticated loopback runtime. Never follow a renderer URL.
		if op == "mcp" {
			// Only the fixed read-only probe is available to the renderer.
			raw = json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"hosts_list","arguments":{"ping":true}}}`)
		}
		res, err := d.client.Call(c, "ui", op, raw)
		if err != nil && ctx.Err() == nil && errors.Is(c.Err(), context.DeadlineExceeded) && err.Error() == "ERR_NODE_UNREACHABLE" {
			err = p.ErrTimeout
		}
		if err == nil && op == "audit_export" {
			res, err = saveAudit(d.dir, res)
		}
		reply(res, err)
	}()
}

func (d *document) updateAction(ctx context.Context, action string, approved map[string]bool) (update.Status, error) {
	m := d.updates
	if m == nil {
		return update.Status{}, p.Code("ERR_UNAVAILABLE")
	}
	status := m.Status()
	var err error
	switch action {
	case "window:update-status":
	case "window:update-check":
		err = m.Check(ctx)
	case "window:update-download":
		err = m.Download(ctx)
	case "window:update-cancel":
		m.Cancel()
	case "window:update-install":
		system, _ := d.host.Target()
		if system == "linux" {
			if status.State != "ready" || status.Command == "" {
				return status, p.ErrParams
			}
			return status, nil
		}
		if d.engine == nil {
			err = m.Install(ctx)
		} else {
			err = m.InstallWhenIdle(ctx, func() (bool, bool) { return d.engine.ReserveUpdate(approved) }, d.engine.ResumeAfterUpdateFailure)
		}
	case "window:update-open-dir", "window:open-release":
		opener, ok := d.host.(ports.UpdateOpener)
		if !ok {
			return status, p.Code("ERR_UNAVAILABLE")
		}
		target := update.ReleasePage(status.Latest)
		if action == "window:update-open-dir" {
			target = status.Directory
			if status.State != "ready" || !filepath.IsAbs(target) || target != filepath.Join(d.dir, "updates") || status.Path != filepath.Join(target, status.AssetName) {
				return status, p.ErrParams
			}
			info, e := os.Lstat(target)
			if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return status, p.Code("ERR_UPDATE_DISK")
			}
		}
		if opener.OpenUpdateTarget(target) != nil {
			return status, p.Code("ERR_UPDATE_OPEN")
		}
	default:
		return status, p.ErrParams
	}
	if err != nil {
		code, _, _ := strings.Cut(err.Error(), " · ")
		return status, p.Code(code)
	}
	return m.Status(), nil
}

func (d *document) attachUpdates(ctx context.Context, s Surface) {
	h, ok := d.host.(update.Host)
	if !ok {
		return
	}
	d.updates = update.NewManager(h, Version, filepath.Join(d.dir, "updates"), func(state update.Status) {
		if ctx.Err() != nil {
			return
		}
		data, err := json.Marshal(p.Object{"v": 1, "nonce": d.nonce, "event": "window:update", "result": state})
		if err == nil {
			s.Deliver(string(data))
		}
		if d.prefs != nil {
			d.prefs.signal()
		}
		if state.InstallerStarted {
			s.ForceQuit()
		}
	})
}

// WebView downloads are disabled. Save only the server's export, with an
// exclusive file name under the private instance directory.
func saveAudit(dir string, raw json.RawMessage) (json.RawMessage, error) {
	var report struct{ Format, Content string }
	if json.Unmarshal(raw, &report) != nil || (report.Format != "jsonl" && report.Format != "csv") {
		return nil, p.ErrParams
	}
	f, err := os.CreateTemp(dir, "audit-*."+report.Format)
	if err != nil {
		return nil, p.ErrIO
	}
	_, err = f.WriteString(report.Content)
	if errors.Join(err, f.Close()) != nil {
		_ = os.Remove(f.Name())
		return nil, p.ErrIO
	}
	return json.Marshal(p.Object{"path": f.Name(), "format": report.Format})
}

func loginLaunch() bool {
	return len(os.Args) == 2 && os.Args[1] == "--autostart" && os.Getenv("OCTACT_HOME") == ""
}

func DesktopDir() (string, error) {
	if loginLaunch() {
		return config.DefaultHome()
	}
	if len(os.Args) == 3 && os.Args[1] == "--instance-dir" && filepath.IsAbs(os.Args[2]) && filepath.Clean(os.Args[2]) == os.Args[2] {
		return os.Args[2], nil
	}
	if len(os.Args) != 1 {
		return "", p.ErrParams
	}
	return config.Home()
}

// A cold second launch may race the lock holder publishing runtime.json.
// Retry only discovery. Never replay the authenticated show operation.
func wakeDesktop(ctx context.Context, h ports.Host, dir string, wait bool) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		rt, running, err := localapi.Running(ctx, h, dir)
		if err != nil {
			return false, err
		}
		if running {
			if fg, ok := h.(interface{ AllowForeground(int) }); ok && rt.PID > 0 {
				fg.AllowForeground(rt.PID)
			}
			reply, err := rt.Call(ctx, "ui", "window_show", nil)
			if err != nil {
				if err.Error() == "ERR_HEADLESS_DISPLAY" {
					if ports.SystemLocale(h) == "en-US" {
						return false, errors.New("ERR_HEADLESS_DISPLAY · Stop the headless service for this instance before starting the workbench")
					}
					return false, errors.New("当前实例正以无头服务模式运行，请先停止服务再启动工作台。ERR_HEADLESS_DISPLAY")
				}
				return false, err
			}
			var result struct {
				OK bool `json:"ok"`
			}
			if json.Unmarshal(reply, &result) != nil || !result.OK {
				return false, p.Code("ERR_LOCAL_API")
			}
			return true, nil
		}
		if !wait {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
	}
}

// Desktop shares the engine lifetime across window hides and restores.
func Desktop(h ports.Host, s Surface, dir, folder string) (err error) {
	html, e := VerifiedResource(filepath.Join(folder, "workbench.html"), DesktopHash)
	if e != nil {
		return e
	}
	if updater, ok := h.(update.Native); ok {
		lock, e := GuardHelper(updater)
		if e != nil {
			return update.DialogError(e, ports.SystemLocale(h))
		}
		defer lock.Close()
	}
	ctx, cancel := signalContext(h)
	defer cancel()
	if startup, ok := s.(interface{ WatchStartup(context.CancelFunc) }); ok {
		startup.WatchStartup(cancel)
		if err := ctx.Err(); err != nil {
			return err
		}
	}

	login := loginLaunch()
	if login {
		startup, ok := h.(ports.LoginStartup)
		if !ok {
			return p.ErrUnavailable
		}
		enabled, err := startup.LoginEnabled()
		if err != nil {
			return p.Code("ERR_AUTOSTART")
		}
		if !enabled {
			return nil
		}
		if _, running, err := localapi.Running(ctx, h, dir); running || err != nil {
			return err
		}
	} else if shown, err := wakeDesktop(ctx, h, dir, false); shown || err != nil {
		return err
	}
	engine := node.New(h, dir, Version)
	ready := make(chan struct{})
	engine.AttachWindow(func(request context.Context) error {
		select {
		case <-ready:
			if ctx.Err() != nil {
				return p.Code("ERR_UNAVAILABLE")
			}
			s.Window("show")
			return nil
		case <-request.Done():
			return p.Code("ERR_TIMEOUT")
		case <-ctx.Done():
			return p.Code("ERR_UNAVAILABLE")
		}
	}, s.TraySupported)
	if e = engine.Start(ctx); e != nil {
		if lock, ok := h.(interface{ InstanceBusy(error) bool }); ok && lock.InstanceBusy(e) {
			if login {
				return nil
			}
			_, err := wakeDesktop(ctx, h, dir, true)
			return err
		}
		return e
	}
	var d document
	defer func() {
		cancel()
		deadline, done := context.WithTimeout(context.Background(), 3*time.Second)
		defer done()
		if d.updates != nil {
			err = errors.Join(err, d.updates.Close(deadline))
		}
		if d.prefs != nil {
			d.prefs.mu.Lock()
			err = errors.Join(err, d.prefs.sync(time.Now()))
			d.prefs.mu.Unlock()
		}
		err = errors.Join(err, engine.Stop(deadline))
	}()

	client, e := localapi.Client(h, dir)
	if e != nil {
		return e
	}
	var random [32]byte
	rand.Read(random[:])
	d = document{
		engine: engine,
		nonce:  base64.RawURLEncoding.EncodeToString(random[:]),
		busy:   make(chan struct{}, DesktopConcurrency),
		client: client,
		host:   h,
		dir:    dir,
	}
	d.attachUpdates(ctx, s)
	if d.updates != nil {
		// Setup relaunches with an explicit instance path, including for
		// the default desktop. Keep login management on that instance only.
		home, homeErr := config.DefaultHome()
		standard := os.Getenv("OCTACT_HOME") == "" && homeErr == nil && dir == home
		d.prefs = newPreferences(h, dir, engine.Fresh(), standard, d.updates, engine.Activity)
		d.prefs.nativeOnly = node.NativeOnly
	}
	html = bytes.ReplaceAll(html, []byte("OCTACT_DOCUMENT_TOKEN"), []byte(d.nonce))
	if frame, ok := s.(interface{ Configure(*ports.WindowState) }); ok {
		path := filepath.Join(dir, "window.json")
		var state ports.WindowState
		if h.CheckFile(path) == nil {
			if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() <= 1024 {
				if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &state) != nil {
					state = ports.WindowState{}
				}
			}
		}
		if !state.Valid() {
			state = ports.WindowState{Width: 1200, Height: 820}
		}
		state.Background = login && engine.CloseToTray()
		state.Version, state.CloseToTray = Version, engine.CloseToTray
		state.Theme, state.Active = engine.Theme(), engine.ActiveSessions
		frame.Configure(&state)
		defer func() {
			if err == nil && state.Valid() {
				data, _ := json.Marshal(state)
				err = ports.SaveState(h, path, data)
			}
		}()
	}
	runtime, e := json.Marshal(p.Object{"addr": client.Addr, "token": client.Token, "theme": engine.Theme()})
	if e != nil || bytes.Count(html, []byte("OCTACT_RUNTIME_CONFIG")) != 1 {
		return p.Code("ERR_LOCAL_API")
	}
	html = bytes.Replace(html, []byte("OCTACT_RUNTIME_CONFIG"), runtime, 1)
	go func() {
		select {
		case <-engine.Done():
			cancel()
		case <-ctx.Done():
		}
	}()
	// The first bridge call establishes that the native surface is ready.
	watch := sync.OnceFunc(func() {
		if ctx.Err() != nil {
			return
		}
		close(ready)
		if started, ok := s.(interface{ DesktopReady() }); ok {
			started.DesktopReady()
		}
		if d.prefs != nil {
			go d.prefs.run(ctx, func(v preferences) {
				raw, err := json.Marshal(p.Object{"v": 1, "nonce": d.nonce, "event": "window:preferences", "result": v})
				if err == nil && ctx.Err() == nil {
					s.Deliver(string(raw))
				}
			})
		}
		go engine.WatchInbound(ctx, func(state node.InboundStatus) {
			s.SetInbound(len(state.Peers), state.ActiveSessions)
			raw, err := json.Marshal(p.Object{"v": 1, "nonce": d.nonce, "event": "window:inbound", "result": state})
			if err == nil && ctx.Err() == nil {
				s.Deliver(string(raw))
			}
		})
	})
	return s.Run(ctx, html, func(line string) { watch(); d.receive(ctx, s, line) })
}
