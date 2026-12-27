package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"octact/core/internal/cli"
	"octact/core/internal/policy"
	p "octact/core/internal/protocol"
)

func (c *Client) DesktopName() string { return "node-" + opaque(c.id)[:8] }

// Leave an incompatible existing service untouched, even if currently idle.
func (c *Client) Compatible(r object) bool {
	s, ok := r["status"].(object)
	if !ok {
		return false
	}
	switch r["mode"] {
	case "restricted":
		return r["listening"] == false && s["indicator_ready"] == false
	case "desktop":
		return !c.OutboundOnly
	case "unregistered":
		return !c.OutboundOnly && r["listening"] == false && s["indicator_ready"] == false
	}
	return false
}

func incomingName(fp string, aliases map[string]string) string {
	if name := aliases[fp]; name != "" {
		return name
	}
	return "peer-" + opaque(fp)[:10]
}

func (d *daemon) workbench() (object, error) {
	system, _ := d.Host.Target()
	mode := "unregistered"
	if d.OutboundOnly {
		mode = "restricted"
	}
	if d.ShowIndicator && !d.Headless && !d.OutboundOnly {
		mode = "desktop"
	}
	out := object{"mode": mode, "listening": d.listener.Load() != nil, "name": "node-" + opaque(d.id)[:8], "os": system, "status": d.inspect(), "pending": "", "active": nil, "policy": nil, "routes": []object{}}
	out["network"] = d.networkState()
	peers := d.node.Peers(false)
	aliases := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(peers)) {
		aliases[peers[name].FP] = name
	}
	// Only authenticated, non-secret state may cross the renderer boundary.
	out["session"] = nil
	if v := d.view.Load(); v != nil && v.ctx.Err() == nil && !d.paused() {
		switch {
		case v.sharing != nil && out["network"] == v.sharing.mode:
			s := v.sharing
			if fp := s.approved.Load(); fp != nil {
				out["session"] = object{"peer": incomingName(*fp, aliases), "connected": d.node.GuestConnected(true), "mode": s.mode}
			} else {
				out["session"] = object{"expires_at": timestamp(s.until)}
			}
		case v.guest != nil && out["network"] == "paired":
			route := "lan"
			if v.guest.mesh != nil {
				route = "cross"
			}
			out["session"] = object{"peer": v.guest.peer.Name, "connected": d.node.GuestConnected(false), "mode": route}
		}
	}
	out["application"] = nil
	if pending, ok := d.node.Pending(); ok {
		out["pending"] = pending.ID
		out["application"] = object{"id": pending.ID, "name": incomingName(pending.FP, aliases), "scopes": pending.Scopes, "expires_at": timestamp(pending.Expires)}
	}
	d.activity.mu.Lock()
	if d.activity.count > 0 && mode == "desktop" && out["listening"] == true && !d.paused() && d.indicatorReady() {
		out["active"] = object{"source": incomingName(d.activity.fp, aliases), "action": d.activity.method}
	}
	d.activity.mu.Unlock()
	v := d.view.Load()
	if v == nil || !d.ready() {
		return out, nil
	}
	pol, e := policy.Parse(v.raw)
	if e != nil {
		return nil, e
	}
	summary := pol.Summary()
	summary["generation"] = v.generation
	summary["path"] = d.path("policy.yaml")
	out["policy"] = summary
	routes := []object{}
	for _, key := range slices.Sorted(maps.Keys(peers)) {
		peer := peers[key]
		endpoint := strings.Join(peer.Endpoints, ", ")
		if v.guest != nil && v.guest.peer.Name == key {
			endpoint = "局域网 · 本轮只读"
			if peer.Overlay {
				endpoint = "EasyTier · 本轮只读"
			}
		} else if peer.Overlay {
			endpoint = "EasyTier · 上次连接已结束"
		}
		routes = append(routes, object{"temporary": v.guest != nil && v.guest.peer.Name == key, "name": key, "endpoint": endpoint, "scopes": peer.Scopes, "enabled": v.pins[key].FP == peer.FP, "subject": d.log.Subject("local/" + d.owner.AccountID + "/" + key)})
	}
	out["routes"] = routes
	return out, nil
}

// Panel is a native, user-present surface. The renderer cannot answer it.
type Panel interface {
	Prompt(context.Context, string, string) (string, bool)
	Update(context.Context) error
}

type Workbench struct {
	*Client
	Panel
	mu          sync.Mutex
	authorized  map[string]bool
	crossTarget string
	history     map[string][]int64
	revision    uint64
}

func (w *Workbench) admin(ctx context.Context, verb string, a object) (object, error) {
	id, e := p.NewUUIDv7(time.Now)
	if e != nil {
		return nil, e
	}
	r := cli.AdminRequest{Verb: verb, Args: a, RequestID: id}
	if verb == "invite" {
		r.OnReveal = func(ctx context.Context, event cli.RevealEvent) error {
			if _, ok := w.Prompt(ctx, "reveal", string(event.URI)); !ok {
				return unavailable
			}
			return event.Shown(ctx, event.RequestID)
		}
	}
	reply, e := w.Admin(ctx, r)
	if e == nil && verb == "workbench" && !w.Compatible(reply.Result) {
		return nil, unavailable
	}
	return reply.Result, e
}

func rows(r object, key string) []object {
	out := []object{}
	list, _ := r[key].([]any)
	for _, v := range list {
		out = append(out, v.(object))
	}
	return out
}

func (w *Workbench) nodes(ctx context.Context, version uint64) (any, error) {
	r, e := w.admin(ctx, "workbench", object{})
	if e != nil {
		return nil, e
	}
	status := r["status"].(object)
	if status["policy_valid"] != true || status["audit_ready"] != true {
		return nil, unavailable
	}
	cached := map[string]p.HostInfo{}
	if status["paused"] != true {
		hosts, e := w.Hosts(ctx)
		if e != nil {
			return nil, e
		}
		for _, host := range hosts {
			cached[host.Alias] = host
		}
	}
	allowed := map[string]bool{}
	cross := ""
	list := rows(r, "routes")
	for _, n := range list {
		name := text(n, "name")
		h, ok := cached[name]
		n["allowed"] = n["enabled"]
		delete(n, "enabled")
		n["state"], n["os"], n["latency"] = "ERR_TARGET_DENIED", "未知", nil
		if n["allowed"] == true {
			n["state"] = "ERR_REMOTE_PAUSED"
			if ok {
				allowed[name] = true
				if n["temporary"] == true && strings.HasPrefix(text(n, "endpoint"), "EasyTier") {
					cross = name
				}
				n["state"] = "ERR_SESSION_UNAVAILABLE"
				if h.OS != nil {
					n["os"] = *h.OS
				}
				// Hosts latency measures session establishment, not status RPC time.
				if h.Online != nil && !*h.Online {
					n["state"] = "ERR_NODE_UNREACHABLE"
				}
			}
		}
	}
	w.mu.Lock()
	if version == w.revision {
		w.authorized = allowed
		w.crossTarget = cross
	}
	w.mu.Unlock()
	return list, nil
}

func (w *Workbench) probeNode(ctx context.Context, target string, doctor bool) (any, error) {
	w.mu.Lock()
	ok := w.authorized[target]
	version, cross := w.revision, w.crossTarget == target
	w.mu.Unlock()
	if !ok {
		return nil, p.Code("ERR_TARGET_DENIED")
	}
	start := time.Now()
	call := func(method string) (object, error) {
		r, e := w.Call(ctx, p.Invocation{Target: target, Method: method, Payload: object{}, TimeoutMS: 10000})
		return r.Result, e
	}
	status, e := call("node.status")
	if e != nil {
		return nil, e
	}
	state := status["gui_unavailable_reason"]
	if state == nil {
		state = "OK"
	}
	if doctor {
		report, e := call("node.doctor")
		if e != nil {
			return nil, e
		}
		mib, e := report["disk_free_mib"].(json.Number).Int64()
		if e != nil {
			return nil, e
		}
		return object{"state": state, "tcp": report["tcp"], "freeGiB": mib / 1024}, nil
	}
	elapsed := time.Since(start).Milliseconds()
	result := object{"state": state, "os": status["os"]}
	if cross {
		result["path"] = "unknown"
		if info, err := w.admin(ctx, "inspect", object{}); err == nil {
			if diag, ok := info["cross"].(object); ok {
				result["path"] = diag["path"]
			}
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if version != w.revision || !w.authorized[target] {
		return nil, policy.ErrRevoked
	}
	if w.history == nil {
		w.history = map[string][]int64{}
	}
	history := append(w.history[target], elapsed)
	history = history[max(0, len(history)-30):]
	w.history[target] = history
	result["history"] = slices.Clone(history)
	return result, nil
}

func opaque(fp string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(fp)))[:32] }

func (w *Workbench) Execute(ctx context.Context, op string, a object) (any, error) {
	w.mu.Lock()
	switch op {
	case "listNodes", "pause", "requestPolicy", "requestForget", "requestRoute", "requestPair", "requestCancelConnect":
		w.revision++
		w.authorized = nil
		if op == "pause" || op == "requestPair" || op == "requestCancelConnect" {
			w.history = nil
		}
		if op == "requestForget" || op == "requestRoute" {
			delete(w.history, text(a, "target"))
		}
	}
	version := w.revision
	w.mu.Unlock()
	switch op {
	case "waitApplication":
		return w.Applications.wait(ctx), nil
	case "applicationShown":
		w.Applications.mark(text(a, "id"), false)
		return true, nil
	case "pause":
		_, e := w.Pause(ctx, cli.PauseRequest{})
		return object{"paused": true}, e
	case "listNodes":
		return w.nodes(ctx, version)
	case "readStatus", "runDoctor":
		return w.probeNode(ctx, text(a, "target"), op == "runDoctor")
	case "previewPolicy", "readIdentity":
		r, e := w.admin(ctx, "workbench", object{})
		if e != nil {
			return nil, e
		}
		s := r["status"].(object)
		if op == "previewPolicy" {
			if r["policy"] == nil {
				return nil, unavailable
			}
			return r["policy"], nil
		}
		if s["paused"] == true || r["pending"] != "" || s["enabled"] == false && r["network"] != "joining" {
			w.Prompt(ctx, "dismiss", "")
		}
		restricted := r["mode"] != "desktop" || w.OutboundOnly
		indicator := !restricted && s["indicator_ready"] == true
		// Use the same authenticated workbench snapshot for the indicator,
		// pending approval and inbound ceiling. Do not race a second policy query.
		summary, _ := r["policy"].(object)
		session, _ := r["session"].(object)
		if session["mode"] == "cross" && session["connected"] == true && r["network"] == "cross" {
			if diag, ok := s["cross"].(object); ok {
				session["path"] = diag["path"]
			}
		}
		return object{"session": r["session"], "maximum": summary["maximum"], "application": r["application"], "network": r["network"], "restricted": restricted, "configured": s["enabled"], "name": r["name"], "os": r["os"], "active": r["active"], "pending": r["pending"], "listen": s["listen"], "paused": s["paused"], "enabled": indicator && s["paused"] == false && r["listening"] == true && s["enabled"] == true, "indicator": indicator, "valid": s["policy_valid"], "audit": s["audit_ready"]}, nil
	case "listPending", "listPeers":
		verb := "pending"
		if op == "listPeers" {
			verb = "peers"
		}
		r, e := w.admin(ctx, verb, a)
		if e != nil {
			return nil, e
		}
		items := rows(r, "items")
		aliases := map[string]string{}
		if len(items) > 0 {
			out, err := w.admin(ctx, "peers", object{"direction": "outbound"})
			if err != nil {
				return nil, err
			}
			for _, peer := range rows(out, "items") {
				aliases[text(peer, "fp")] = text(peer, "name")
			}
		}
		for _, n := range items {
			n["name"] = incomingName(text(n, "fp"), aliases)
			if verb == "peers" {
				fp := text(n, "fp")
				if !p.ValidFingerprint(fp) {
					return nil, auth
				}
				n["id"], n["fingerprint"] = opaque(fp), fp[:16]
			}
			delete(n, "fp")
			delete(n, "os")
			delete(n, "enabled")
		}
		return items, nil
	case "readAudit":
		if a["export"] == true {
			break
		}
		a["action"] = "search"
		r, e := w.admin(ctx, "audit", a)
		if e != nil {
			return nil, e
		}
		list := []object{}
		for _, n := range rows(r, "items") {
			value, ok := n["ts"].(json.Number)
			if !ok {
				return nil, p.ErrRequest
			}
			ts, e := value.Int64()
			if e != nil {
				return nil, e
			}
			list = append(list, object{"utc": timestamp(time.UnixMilli(ts)), "seq": n["seq"], "method": n["method"], "direction": n["direction"], "subject": n["subject"], "request_id": n["request_id"], "result": n["result_code"], "duration": n["duration_ms"]})
		}
		if r["next_cursor"] == "" {
			r["next_cursor"] = nil
		}
		return object{"items": list, "next_cursor": r["next_cursor"]}, nil
	}
	return w.managePanel(ctx, op, a)
}
