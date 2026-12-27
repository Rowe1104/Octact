package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"octact/core/internal/cli"
	"octact/core/internal/ipc"
	p "octact/core/internal/protocol"
	node "octact/core/internal/runtime"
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
	Prompt(context.Context, string, string) (string, bool)
}

type nativePanels struct {
	Surface
	host update.Host
}

func (n nativePanels) Update(ctx context.Context) error {
	if _, yes := n.Prompt(ctx, "confirm", "当前版本 "+Version+" · 连接 GitHub 检查 Octact 桌面版？"); !yes {
		return p.Code("ERR_CANCELLED")
	}
	var msg bytes.Buffer
	code := update.Desktop(ctx, n.host, Version, []string{"check"}, &msg, &msg)
	n.Prompt(ctx, "info", msg.String())
	if code != 0 {
		return p.Code("ERR_UNAVAILABLE")
	}
	return nil
}

type document struct {
	nonce      string
	last       uint64
	windowLast uint64
	busy       chan struct{}
	panel      sync.Mutex
	stop       sync.Mutex
	work       *node.Workbench
}

var auditSubject = regexp.MustCompile("^sub_[a-f0-9]{16}$")
var pruneID = regexp.MustCompile("^prune-f[0-9]+-s[0-9]+$")
var decimalID = regexp.MustCompile("^[1-9][0-9]{0,15}$")
var cursorPattern = regexp.MustCompile("^[a-zA-Z0-9_.-]+$")
var opaqueID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,96}$")

func validDesktop(op string, a p.Object) bool {
	exact := func(keys ...string) bool {
		if len(keys) != len(a) {
			return false
		}
		for _, key := range keys {
			if a[key] == nil {
				return false
			}
		}
		return true
	}
	target, _ := a["target"].(string)
	id, _ := a["id"].(string)
	_, boolean := a["enabled"].(bool)
	switch op {
	case "waitApplication", "listNodes", "previewPolicy", "readIdentity", "listPending", "requestCancelConnect", "requestResume", "requestUpdate", "requestFingerprint", "pause":
		return len(a) == 0
	case "readStatus", "runDoctor", "requestForget", "requestRoute":
		return target != "local" && p.ValidAlias(target) && (op == "requestRoute" && boolean && exact("target", "enabled") || op != "requestRoute" && exact("target"))
	case "requestPair":
		return len(a) == 0 || exact("temporary") && a["temporary"] == true
	case "requestInvite":
		return len(a) == 0 || exact("mode") && (a["mode"] == "lan" || a["mode"] == "cross")
	case "requestServe":
		return exact("enabled") && boolean
	case "listPeers":
		return exact("direction") && a["direction"] == "inbound"
	case "requestPolicy":
		return exact("action") && (a["action"] == "check" || a["action"] == "apply")
	case "applicationShown", "requestApprove", "requestReject":
		return exact("id") && opaqueID.MatchString(id)
	case "requestGrant", "requestRevoke":
		gen, ok := a["generation"].(json.Number)
		n, e := strconv.ParseUint(gen.String(), 10, 53)
		if !ok || n == 0 || e != nil || !opaqueID.MatchString(id) {
			return false
		}
		if op == "requestRevoke" {
			return exact("id", "generation")
		}
		values, ok := a["scopes"].([]any)
		if !ok || !exact("id", "generation", "scopes") {
			return false
		}
		seen := map[string]bool{}
		for _, v := range values {
			s, _ := v.(string)
			if !slices.Contains([]string{"readonly", "exec", "sync", "gui.inspect", "gui.input", "tunnel"}, s) || seen[s] {
				return false
			}
			seen[s] = true
		}
		return seen["readonly"] && (!seen["gui.input"] || seen["gui.inspect"])
	case "readAudit":
		for k, v := range a {
			s, ok := v.(string)
			if k == "export" {
				if v != true || a["cursor"] != nil {
					return false
				}
				continue
			}
			if !ok || len(s) > 1024 || !cursorPattern.MatchString(strings.ReplaceAll(s, ":", ".")) {
				return false
			}
			switch k {
			case "from", "to":
				const format = "2006-01-02T15:04:05.000Z"
				t, e := time.Parse(format, s)
				if e != nil || t.UTC().Format(format) != s {
					return false
				}
			case "direction":
				if !slices.Contains([]string{"inbound", "outbound", "local"}, s) {
					return false
				}
			case "method":
				if !slices.Contains(p.RuntimeMethods(), s) && !slices.Contains(strings.Fields("pair.complete admin.pause admin.resume admin.serve admin.invite admin.approve admin.reject admin.grant admin.revoke admin.forget admin.pair admin.policy admin.inspect admin.identity admin.pending admin.peers admin.audit audit.prune"), s) {
					return false
				}
			case "subject":
				if !auditSubject.MatchString(s) {
					return false
				}
			case "result":
				if _, ok := p.Code(s).Number(); s != "OK" && !ok {
					return false
				}
			case "request_id":
				if !pruneID.MatchString(s) && s != "pause" && !ipc.ValidUUIDv7(s) {
					return false
				}
			case "cursor":
				if !cursorPattern.MatchString(s) {
					return false
				}
			default:
				return false
			}
		}
		return a["from"] != nil && a["to"] != nil && a["from"].(string) < a["to"].(string)
	}
	return false
}

// Called serially by the trusted main-frame listener. Never interpret a
// renderer-supplied string as a native prompt, a destination or a command.
func (d *document) receive(ctx context.Context, s Surface, line string) {
	if len(line) < 2 || len(line) > 65537 || ctx.Err() != nil {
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
		if host, ok := s.(interface{ Window(string) }); ok && slices.Contains([]string{"minimize", "maximize", "restore", "close", "light", "dark"}, action) {
			host.Window(action)
		}
		return
	}
	if e != nil || len(m) != 5 || m["nonce"] != d.nonce || m["v"] != json.Number("1") || !decimalID.MatchString(id) || n <= d.last || n > 9007199254740991 {
		return
	}
	d.last = n
	op, _ := m["op"].(string)
	a, ok := m["args"].(p.Object)
	reply := func(result any, e error) {
		env := p.Object{"v": 1, "nonce": d.nonce, "id": id}
		failure := func(err error) { delete(env, "result"); r, _ := p.FailureEnvelope(err, ""); env["error"] = r["error"] }
		if e != nil {
			failure(e)
		} else {
			env["result"] = result
		}
		b, e := json.Marshal(env)
		if e != nil || len(b) > 65536 {
			failure(p.ErrLimit)
			b, _ = json.Marshal(env)
		}
		if ctx.Err() == nil {
			s.Deliver(string(b))
		}
	}
	if !ok || !validDesktop(op, a) || !(line[0] == 'S' && op == "pause" || line[0] == 'A' && op != "pause") {
		reply(nil, p.ErrParams)
		return
	}
	if op == "pause" {
		if !d.stop.TryLock() {
			reply(nil, p.Code("ERR_BUSY"))
			return
		}
	} else {
		select {
		case d.busy <- struct{}{}:
		default:
			reply(nil, p.Code("ERR_BUSY"))
			return
		}
	}
	go func() {
		if op != "pause" {
			defer func() { <-d.busy }()
		} else {
			defer d.stop.Unlock()
		}
		budget := 29 * time.Second
		if strings.HasPrefix(op, "request") && op != "requestCancelConnect" || a["export"] == true {
			if !d.panel.TryLock() {
				reply(nil, p.Code("ERR_BUSY"))
				return
			}
			defer d.panel.Unlock()
			budget = 299 * time.Second
		}
		c, cancel := context.WithTimeout(ctx, budget)
		defer cancel()
		reply(d.work.Execute(c, op, a))
	}()
}

func DesktopDir() (string, error) {
	if len(os.Args) == 3 && os.Args[1] == "--instance-dir" && filepath.IsAbs(os.Args[2]) && filepath.Clean(os.Args[2]) == os.Args[2] {
		return os.Args[2], nil
	}
	base, e := os.UserConfigDir()
	if len(os.Args) != 1 || e != nil {
		return "", p.ErrParams
	}
	return filepath.Join(base, "Octact", "default"), nil
}

// Desktop owns only the daemon whose lifetime lock it acquired. An existing
// instance is never restarted, stopped on window close, or replayed on loss.
func Desktop(h ports.Host, s Surface, dir, folder string) error {
	html, e := VerifiedResource(filepath.Join(folder, "workbench.html"), DesktopHash)
	if e != nil {
		return e
	}
	updater := h.(update.Host)
	lock, e := GuardHelper(updater)
	if e != nil {
		return e
	}
	defer lock.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// A local client needs a valid bootstrap alias but never starts a service.
	// Bind the advertised name to the authenticated account and instance below.
	cfg := node.Config{Applications: new(node.Applications), Host: h, Dir: dir, Name: "workbench", Version: Version, ShowIndicator: true}
	if reporter, ok := s.(interface{ StartupStage(string) }); ok {
		cfg.Startup = reporter.StartupStage
		cfg.Startup("client-config")
	}
	if restricted, ok := s.(interface{ OutboundOnly() bool }); ok && restricted.OutboundOnly() {
		cfg.OutboundOnly = true
		cfg.ShowIndicator = false
	}
	c, e := node.NewClient(cfg, false)
	if e != nil {
		return e
	}
	defer c.Close()
	c.ExistingOnly = true
	end := make(chan error, 1)
	// A compositor without a verifiable always-on-top surface cannot
	// register an indicator. Explicitly keep this installation outbound only.
	if cfg.OutboundOnly {
		if _, ok := s.Prompt(ctx, "confirm", "ERR_UNAVAILABLE · 无法验证常驻急停条。仅以受限模式打开？不能在此开启入站或恢复服务，已有其他服务须另行检查。"); !ok {
			return nil
		}
	}
	cfg.Name = c.DesktopName()
	go func(done chan<- error) { done <- node.Serve(ctx, cfg) }(end)
	defer func() {
		cancel()
		if end != nil {
			<-end
		}
	}()
	wait, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	for {
		select {
		case e := <-end:
			end = nil
			if e != p.Code("ERR_BUSY") {
				return e
			}
		case <-wait.Done():
			return p.Code("ERR_UNAVAILABLE")
		case <-time.After(75 * time.Millisecond):
			id, _ := p.NewUUIDv7(time.Now)
			if snapshot, e := c.Admin(wait, cli.AdminRequest{RequestID: id, Verb: "workbench", Args: p.Object{}}); e == nil {
				if !c.Compatible(snapshot.Result) {
					return p.Code("ERR_SESSION_UNAVAILABLE")
				}
				goto ready
			}
		}
	}
ready:
	if end == nil {
		c.Applications = nil
	} // A different process owns the service and its compiler cache.
	if cfg.Startup != nil {
		cfg.Startup("admin-authenticated")
	}
	var random [32]byte
	rand.Read(random[:])
	d := document{nonce: base64.RawURLEncoding.EncodeToString(random[:]), busy: make(chan struct{}, 7), work: &node.Workbench{Client: c, Panel: nativePanels{s, updater}}}
	html = bytes.ReplaceAll(html, []byte("OCTACT_DOCUMENT_TOKEN"), []byte(d.nonce))
	return s.Run(ctx, html, func(line string) { d.receive(ctx, s, line) })
}
