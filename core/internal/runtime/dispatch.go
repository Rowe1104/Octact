package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/identity"
	"octact/core/internal/policy"
	p "octact/core/internal/protocol"
	"octact/core/internal/providers/execprov"
	"octact/core/internal/providers/logprov"
	"octact/core/internal/providers/syncprov"
	"octact/core/internal/requests"
	"octact/core/internal/transport"
)

const syncBusy = syncprov.Busy

func code(err error) p.Code {
	var c p.Code
	if errors.As(err, &c) {
		return c
	}
	if errors.Is(err, context.Canceled) {
		return "ERR_CANCELLED"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "ERR_TIMEOUT"
	}
	return p.ErrInternal
}
func reply(id any, res object, err error) object {
	r := object{"jsonrpc": "2.0", "id": id}
	if err != nil {
		v, _ := p.FailureEnvelope(err, "")
		r["error"] = v["error"]
	} else {
		r["result"] = res
	}
	return r
}
func extract(r object) (object, error) {
	if failure, ok := r["error"].(object); ok {
		c, _ := p.ErrorCode(failure)
		return nil, c
	}
	result, ok := r["result"].(object)
	if !ok {
		return nil, p.ErrRequest
	}
	return result, nil
}
func decoded(raw []byte, e error) (object, error) {
	if e != nil {
		return nil, e
	}
	v, e := p.ParseObject(raw)
	if e != nil {
		return nil, e
	}
	return extract(v)
}
func asObject(v any, e error) (object, error) {
	if e != nil {
		return nil, e
	}
	b, e := json.Marshal(v)
	if e != nil {
		return nil, p.ErrEncoding
	}
	return p.ParseObject(b)
}

type access struct {
	d         *daemon
	v         *snapshot
	gen       uint64
	subject   requests.Subject
	authority policy.Authority
}
type accessKey struct{}

func checkSubject(ctx context.Context, s requests.Subject, method, _ string) error {
	a, ok := ctx.Value(accessKey{}).(access)
	if !ok || s != a.subject {
		return auth
	}
	return a.check(ctx, method, nil)
}
func (a access) check(ctx context.Context, method string, payload object) error {
	if err := a.d.stop.Admit(a.gen); err != nil {
		return err
	}
	if a.v.ctx.Err() != nil || ctx.Err() != nil {
		return policy.ErrRevoked
	}
	if a.authority.Direction == policy.Outbound {
		return a.d.pol.CheckRoute(a.authority, method)
	}
	if managed(method) {
		return a.d.pol.CheckManaged(a.authority, method)
	}
	switch method {
	case "node.status", "node.request_status":
		return a.d.pol.Precheck(a.authority, policy.Call{Method: "node.status"})
	case "node.doctor":
		return a.d.pol.Precheck(a.authority, policy.Call{Method: method, Endpoint: endpoint(payload)})
	case "exec.run", "log.tail", "gui.act", "gui.windows", "gui.wait", "gui.snapshot", "gui.ocr", "gui.capture":
		_, e := a.d.pol.ProviderSnapshot(a.authority, method)
		return e
	case "sync.manifest", "sync.apply":
		return a.d.pol.CheckSync(a.authority, method == "sync.apply")
	}
	return p.ErrMethod
}
func endpoint(payload object) string {
	ep, ok := payload["endpoint"].(object)
	if !ok {
		return ""
	}
	addr, e := netip.ParseAddr(text(ep, "ip"))
	if e != nil {
		return "invalid"
	}
	return netip.AddrPortFrom(addr, uint16(p.Integer(ep["port"].(json.Number)))).String()
}

type stream struct {
	read  func(context.Context) ([]byte, error)
	write func([]byte) error
}
type reader struct {
	ctx context.Context
	stream
	buf []byte
}

func (r *reader) Read(b []byte) (int, error) {
	if len(r.buf) == 0 {
		chunk, e := r.read(r.ctx)
		if e != nil {
			return 0, e
		}
		r.buf = chunk
	}
	n := copy(b, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}
func (d *daemon) inbound(ctx context.Context, peer identity.Peer, req object, data *transport.DataStream) (object, error) {
	var s stream
	if data != nil {
		s = stream{func(context.Context) ([]byte, error) { return data.Receive() }, data.Send}
	}
	return d.dispatch(ctx, peer, "local", req, s)
}
func (d *daemon) dispatch(parent context.Context, peer identity.Peer, target string, req object, s stream) (result object, err error) {
	raw, err := p.Encode(p.Request, req)
	if err != nil {
		return nil, err
	}
	method := text(req, "method")
	if !slices.Contains(p.RuntimeMethods(), method) {
		return nil, p.ErrMethod
	}
	payload, budget, id, err := p.ProviderParams(raw, method)
	if err != nil {
		return nil, err
	}
	if !d.ready() {
		d.pause()
		return nil, audit.ErrAudit
	}
	if d.paused() {
		return nil, policy.ErrPaused
	}
	if d.loading.Load() || !d.work.TryRLock() {
		return nil, syncBusy
	}
	defer d.work.RUnlock()
	v := d.view.Load()
	if v == nil || v.ctx.Err() != nil || d.syncer == nil {
		return nil, policy.ErrPaused
	}
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	stop := context.AfterFunc(v.ctx, cancel)
	defer stop()
	a := access{d: d, v: v, gen: d.stop.Generation(), authority: policy.Authority{Direction: policy.Local, Generation: v.generation, LocalACL: v.local}, subject: requests.Subject{Identity: "local/" + d.owner.AccountID, Generation: 1}}
	dir := audit.DirectionLocal
	if peer.FP != "" {
		if target != "local" {
			return nil, policy.ErrTarget
		}
		dir = audit.DirectionInbound
		a.authority = policy.Authority{Direction: policy.Inbound, Generation: v.generation, InboundGrant: peer.Scopes}
		a.subject = requests.Subject{Identity: "inbound/" + peer.FP, Generation: peer.Generation}
	} else if target != "local" {
		dir = audit.DirectionOutbound
		a.authority.Direction = policy.Outbound
		a.authority.BoundAlias = target
		a.subject.Identity += "/" + target
		a.subject.Generation = v.pins[target].Generation
	}
	entry := audit.Entry{Method: method, Subject: a.subject.Identity, Direction: dir, RequestID: id, PolicyGeneration: v.generation}
	started := time.Now()
	defer func() {
		entry.DurationMS = time.Since(started).Milliseconds()
		if e := d.record(entry, audit.StageComplete, err); e != nil {
			err = e
			result = nil
		}
	}()
	if err = a.check(ctx, method, payload); err != nil {
		return nil, err
	}
	if err = d.record(entry, audit.StageAdmit, nil); err != nil {
		return nil, err
	}
	if dir == audit.DirectionOutbound && !strings.HasPrefix(method, "tunnel.") {
		if method == "node.request_status" {
			lookup := context.WithValue(requests.WithRules(ctx, v.rules), accessKey{}, a)
			out, e := decoded(d.ledger.Status(lookup, a.subject, raw))
			if e != nil || out["state"] != "unknown" {
				return out, e
			}
		}

		return d.forward(ctx, v, target, req, s)
	}
	if dir == audit.DirectionInbound {
		g := d.gate.Load()
		if g == nil || !g.Ready() {
			d.pause()
			return nil, policy.ErrPaused
		}
		if !d.Headless {
			var leave func()
			ctx, leave, err = d.activity.enter(ctx, g, peer, method)
			if err != nil {
				return nil, err
			}
			defer leave()
		}
	}
	ctx = context.WithValue(requests.WithRules(ctx, v.rules), accessKey{}, a)
	if err = a.check(ctx, method, payload); err != nil {
		return nil, err
	}
	if managed(method) && id == "" {
		return d.runManaged(ctx, a, method, raw, false)
	}
	ticket := syncprov.Ticket{Authority: a.authority, Generation: a.gen}
	lease := policy.Lease{Authority: a.authority, Store: &d.pol, Current: func() bool { return ctx.Err() == nil && v.ctx.Err() == nil && d.stop.Admit(a.gen) == nil }}
	switch method {
	case "gui.windows", "gui.wait", "gui.snapshot", "gui.ocr", "gui.capture":
		return d.desktopCall(ctx, a, method, payload, s)
	case "node.status":
		system, arch := d.Host.Target()
		display := d.Host.Desktop()
		shell := "/bin/sh"
		if filepath.Separator == '\\' {
			shell = "cmd.exe"
		}
		displays, reason := d.displays(ctx)
		if display == "headless" {
			reason = "ERR_HEADLESS_DISPLAY"
		}
		granted := v.local
		if peer.FP != "" {
			granted = peer.Scopes
		}
		_, caseErr := os.Stat(d.path("INSTALLED"))
		return object{"node_id": d.ids.Fingerprint(), "os": system, "arch": arch, "version": d.Version, "listening": d.listener.Load() != nil, "default_shell": shell, "path_sep": string(filepath.Separator), "case_sensitive_fs": os.IsNotExist(caseErr), "display_server": display, "gui_ready": reason == nil, "gui_unavailable_reason": reason, "displays": displays, "scopes": granted, "paused": d.paused()}, nil
	case "node.doctor":
		free, e := d.Host.Available(d.syncer.Guard().Staging())
		if e != nil {
			return nil, ioError
		}
		n, e := transport.PrivateCount()
		if e != nil {
			return nil, e
		}
		procs, e := d.Host.Processes()
		if e != nil {
			return nil, unavailable
		}
		proxy := false
		for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
			proxy = proxy || os.Getenv(k) != ""
		}
		tcp := "skipped"
		if ep := endpoint(payload); ep != "" {
			tcp, e = transport.Probe(ctx, ep)
			if e != nil {
				return nil, e
			}
		}
		return object{"disk_free_mib": min(free>>20, 2147483647), "private_interfaces": n, "proxy_set": proxy, "process_count": procs, "tcp": tcp}, nil
	case "node.request_status":
		out, e := decoded(d.ledger.Status(ctx, a.subject, raw))
		if e == policy.ErrScope || e == policy.ErrRevoked {
			return object{"state": "unknown"}, nil
		}
		return out, e
	case "sync.manifest":
		return asObject(d.syncer.Manifest(ctx, ticket, text(payload, "root")))
	case "log.tail":
		provider := logprov.Provider{Guard: d.syncer.Guard(), Latch: d.stop, Generation: a.gen, Lease: lease}
		var emit logprov.EmitLine
		if payload["stream"] != nil {
			if s.write == nil {
				return nil, p.ErrStream
			}
			emit = func(ctx context.Context, line string) error {
				b, e := p.EncodeLogLine(line)
				if e != nil {
					return e
				}
				return s.write(b)
			}
		}
		return asObject(provider.Tail(ctx, raw, emit))
	}
	// Exactly one durable reservation per subject, generation and UUID.
	claim, prev, err := d.ledger.Begin(ctx, a.subject, raw)
	if err != nil || claim == nil {
		return decoded(prev, err)
	}
	defer func() {
		cleanup, end := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer end()
		b, _ := json.Marshal(reply(req["id"], result, err))
		if err != nil && (ctx.Err() != nil || err == syncprov.Rollback) {
			b = nil
		}
		if e := claim.Finish(cleanup, b); e != nil {
			result = nil
			err = e
			d.pause()
		}
	}()
	if managed(method) {
		return d.runManaged(ctx, a, method, raw, true)
	}
	used := false
	reserve := func(ctx context.Context, rid string) error {
		if used || rid != id {
			return conflict
		}
		used = true
		return checkSubject(ctx, a.subject, method, id)
	}
	if method == "gui.act" {
		if e := reserve(ctx, id); e != nil {
			return nil, e
		}
		return d.desktopCall(ctx, a, method, payload, s)
	}
	if method == "exec.run" {
		executor, dir, shells := d.Host.Isolated()
		prov := execprov.Provider{Latch: d.stop, Generation: a.gen, Lease: lease, Guard: d.syncer.Guard(), Executor: executor, DefaultDir: dir, Shells: shells, Claim: func(ctx context.Context, rid string, b []byte, _ string) error {
			if !bytes.Equal(raw, b) {
				return conflict
			}
			return reserve(ctx, rid)
		}}
		return asObject(prov.Run(ctx, raw))
	}
	if s.read == nil {
		return nil, p.ErrStream
	}
	var delta syncprov.Delta
	b, _ := json.Marshal(payload)
	if json.Unmarshal(b, &delta) != nil {
		return nil, p.ErrParams
	}
	root := text(payload, "root")
	return asObject(d.syncer.Apply(ctx, ticket, id, root, delta, &reader{ctx: ctx, stream: s}, func(ctx context.Context, rid, base string, diff syncprov.Delta) error {
		if base != root || !slices.Equal(diff.Changes, delta.Changes) || diff.SHA256 != delta.SHA256 || diff.Bytes != delta.Bytes || diff.Revision != delta.Revision {
			return conflict
		}
		return reserve(ctx, rid)
	}))
}

// Write identifiers are persisted separately from payloads and private admin data.
func (i instance) note(id string) error {
	if id == "" {
		return nil
	}
	if !p.ValidUUIDv7(id) {
		return p.ErrParams
	}
	name := fmt.Sprintf("sent/%x", sha256.Sum256([]byte(id)))
	f, e := os.OpenFile(i.path(name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(e) {
		return nil
	}
	if e != nil {
		return ioError
	}
	_, e = f.WriteString(id)
	if e == nil {
		e = f.Sync()
	}
	if f.Close() != nil || e != nil {
		return ioError
	}
	return nil
}
