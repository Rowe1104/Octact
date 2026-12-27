package runtime

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/ipc"
	"octact/core/internal/latch"
	"octact/core/internal/policy"
	p "octact/core/internal/protocol"
)

type inviteKey struct{}
type pinKey struct{}

func (d *daemon) Reveal(ctx context.Context, uri string) error {
	ch, ok := ctx.Value(inviteKey{}).(*ipc.Channel)
	if !ok {
		return auth
	}
	if t, ok := ctx.Value(offerKey{}).(ticket); ok {
		uri = t.seal(uri, d.ids.Certificate().PrivateKey.(ed25519.PrivateKey))
	}
	return ch.Reveal(ctx, []byte(uri))
}
func text(o object, k string) string { s, _ := o[k].(string); return s }
func scopes(a object, key string) []string {
	items, _ := a[key].([]any)
	list := make([]string, 0, len(items))
	for _, v := range items {
		list = append(list, v.(string))
	}
	return list
}
func okay() object                 { return object{"ok": true} }
func timestamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
func (d *daemon) inspect() object {
	st := d.pol.Inspect()
	var listen any = st.Listen
	if v := d.view.Load(); v != nil && v.sharing != nil && (d.paused() || v.ctx.Err() != nil) {
		st.Enabled = false
		listen = nil // An absent temporary address is nullable, never empty text.
	}
	left := int(d.residuals.Load())
	if d.syncer == nil || !d.syncer.Healthy() {
		left++
	}
	return object{"enabled": st.Enabled, "listen": listen, "paused": d.paused(), "policy_valid": st.Valid && d.view.Load() != nil, "audit_ready": d.ready(), "indicator_ready": d.indicatorReady(), "residual_count": left}
}
func (d *daemon) permitted(verb string, a object) error {
	if d.OutboundOnly && (verb == "resume" || verb == "grant" || verb == "approve" || verb == "invite" || verb == "serve" && a["off"] != true) {
		return unavailable
	}
	if verb == "workbench" || verb == "inspect" || verb == "policy" {
		return nil
	}
	if d.view.Load() == nil {
		return policy.ErrPaused
	}
	if !d.ready() {
		return audit.ErrAudit
	}
	if d.paused() {
		switch verb {
		case "identity", "pending", "peers", "reject", "revoke", "forget", "resume":
		case "serve":
			if a["off"] != true {
				return policy.ErrPaused
			}
		default:
			return policy.ErrPaused
		}
	}
	return nil
}
func (d *daemon) manage(ctx context.Context, ch *ipc.Channel) (result object, err error) {
	req := ch.Request
	verb, id := text(req, "verb"), text(req, "request_id")
	a := req["args"].(object)

	d.admin.Lock()
	locked := true
	defer func() {
		if locked {
			d.admin.Unlock()
		}
	}()
	if err = d.permitted(verb, a); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if verb == "workbench" {
		out, err := d.workbench()
		v := d.view.Load()
		d.admin.Unlock()
		locked = false
		if session, ok := out["session"].(object); ok && out["network"] == "cross" && session["connected"] == true {
			if diag := d.crossInfo(ctx, v); diag != nil {
				out["status"].(object)["cross"] = diag
			}
			if d.view.Load() != v || d.paused() {
				return nil, conflict
			}
		}
		return out, err
	}
	if verb == "inspect" {
		out := d.inspect()
		v := d.view.Load()
		d.admin.Unlock()
		locked = false
		if failed := d.lastPair.Load(); failed != nil && time.Now().Before(failed.until) {
			out["last_pair_failure"] = failed.info
		}
		if diag := d.crossInfo(ctx, v); diag != nil {
			out["cross"] = diag
		}
		return out, nil
	}
	read := verb == "audit" && text(a, "export") == "" || slices.Contains([]string{"identity", "pending", "peers"}, verb) || text(a, "action") == "check"
	if !read {
		// The authenticated owner is implicit in this user instance. Reserve
		// before effects. A crash after reservation requires manual inspection.
		f, e := os.OpenFile(d.path("admin/"+id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if os.IsExist(e) {
			return nil, conflict
		}
		if e != nil {
			return nil, ioError
		}
		e = f.Sync()
		if f.Close() != nil || e != nil {
			return nil, ioError
		}
	}
	auditVerb := verb
	if verb == "cancelconnect" {
		auditVerb = "pair"
	}
	if verb == "route" {
		auditVerb = "policy"
	}
	entry := audit.Entry{Direction: audit.DirectionLocal, Method: "admin." + auditVerb, Subject: d.owner.AccountID, RequestID: id, PolicyGeneration: d.pol.Inspect().Generation}
	if d.ready() {
		if e := d.record(entry, audit.StageAdmit, nil); e != nil {
			return nil, e
		}
		defer func() {
			if e := d.record(entry, audit.StageComplete, err); e != nil {
				result = nil
				err = e
			}
		}()
	}
	fp, name := text(a, "fp"), text(a, "name")
	v := d.view.Load()
	switch verb {
	case "audit":
		return d.searchAudit(ctx, a, id)
	case "identity":
		system, _ := d.Host.Target()
		return object{"fp": d.ids.Fingerprint(), "instance": d.id, "name": d.Name, "os": system}, nil
	case "pending":
		items := []object{}
		if x, ok := d.node.Pending(); ok {
			items = append(items, object{"id": x.ID, "fp": x.FP, "name": x.Name, "os": x.OS, "scopes": x.Scopes, "expires_at": timestamp(x.Expires)})
		}
		return object{"items": items}, nil
	case "peers":
		in := a["direction"] == "inbound"
		items := []object{}
		peers := d.node.Peers(in)
		for _, key := range slices.Sorted(maps.Keys(peers)) {
			peer := peers[key]
			enabled := in || v.pins[key].FP == peer.FP
			items = append(items, object{"fp": peer.FP, "name": peer.Name, "scopes": peer.Scopes, "generation": peer.Generation, "enabled": enabled})
		}
		return object{"items": items}, nil
	case "serve":
		if v.sharing != nil && a["off"] == true {
			return okay(), d.load(v.raw, false)
		}
		listen := text(a, "listen")
		if listen != "" && (!d.indicatorReady() || d.probe(ctx) != nil) {
			return nil, unavailable
		}
		raw, e := policy.Edit(v.raw, &listen, "")
		if e != nil {
			return nil, e
		}
		if e = d.load(raw, true); e != nil {
			off := ""
			if closed, x := policy.Edit(v.raw, &off, ""); x == nil {
				if x = d.load(closed, true); x != nil {
					return nil, x
				}
			}
			return nil, e
		}
		return okay(), nil
	case "cancelconnect":
		if c := d.connecting.Load(); c != nil {
			c.cancel()
		} else if v.guest != nil || v.sharing != nil && v.sharing.approved.Load() == nil {
			return okay(), d.load(v.raw, false)
		}
		return okay(), nil
	case "invite":
		if mode := text(a, "mode"); mode != "" {
			d.admin.Unlock()
			locked = false
			return d.offer(ctx, ch, v, mode)
		}
		if v.sharing != nil {
			return nil, syncBusy
		}
		grant := scopes(a, "grant")
		if len(grant) == 0 {
			grant = v.defaults
		}
		until := time.Now().Add(300 * time.Second)
		if !d.indicatorReady() || d.listener.Load() == nil {
			return nil, unavailable
		}
		eps := append([]string{d.pol.Inspect().Listen}, d.Advertise...)
		d.admin.Unlock()
		locked = false
		if e := d.node.Invite(context.WithValue(ctx, inviteKey{}, ch), eps, grant); e != nil {
			return nil, e
		}
		return object{"expires_at": timestamp(until), "scopes": grant}, nil
	case "pair":
		uri := text(a, "uri")
		delete(a, "uri")
		d.admin.Unlock()
		locked = false
		return d.pairGuest(ctx, name, uri, v)
	case "approve", "reject":
		view, ok := d.node.Pending()
		if !ok || view.ID != text(a, "id") {
			return nil, auth
		}
		e := d.node.Decide(view, fp, verb == "approve")
		if e == nil && v.sharing != nil && verb == "approve" {
			v.sharing.approved.Store(&fp)
			d.Applications.mark(view.ID, true)
			d.watchGuest(v, true)
			if m := v.sharing.mesh; m != nil {
				d.watchPeer(v.ctx, m, func() {
					d.admin.Lock()
					defer d.admin.Unlock()
					if d.view.Load() == v && !d.paused() && d.connecting.Load() == nil {
						_ = d.load(v.raw, false)
					}
				})
			}
		}
		if v.sharing != nil && (verb == "reject" || e != nil) {
			if err := d.load(v.raw, false); err != nil {
				return nil, err
			}
		}
		if verb == "reject" && e == auth {
			e = nil
		}
		return okay(), e
	case "grant":
		gen, e := strconv.ParseUint(a["generation"].(json.Number).String(), 10, 64)
		if e != nil {
			return nil, p.ErrParams
		}
		peer := d.node.Peers(true)[fp]
		if peer.Generation != gen {
			return nil, conflict
		}
		list := scopes(a, "scopes")
		if !d.Host.Review(ctx, verb, fmt.Sprintf("%s  %v -> %v", fp, peer.Scopes, list)) {
			return nil, auth
		}
		next, e := d.node.Grant(fp, gen, list, false)
		return object{"generation": next, "scopes": list}, e
	case "revoke":
		if gen, ok := a["generation"].(json.Number); ok && gen.String() != strconv.FormatUint(d.node.Peers(true)[fp].Generation, 10) {
			return nil, conflict
		}
		temporary := v != nil && v.sharing != nil && v.sharing.authorized(fp)
		if temporary {
			// Stop can already have cleared the transient grant. Never fall
			// through to removing a persistent peer with the same pin.
			v.sharing.approved.Store(nil)
			return okay(), d.load(v.raw, false)
		}
		return okay(), d.node.Revoke(fp)
	case "forget":
		if fp != "" && d.node.Peers(false)[name].FP != fp {
			return nil, conflict
		}
		if v.guest != nil && v.guest.peer.Name == name {
			return okay(), d.load(v.raw, false)
		}
		raw, e := policy.Edit(v.raw, nil, name)
		if e != nil {
			return nil, e
		}
		if e = d.node.Forget(name); e != nil {
			return nil, e
		}
		d.cache.drop(name)
		return okay(), d.load(raw, true)
	case "route":
		if v == nil || d.node.Peers(false)[name].FP != fp {
			return nil, conflict
		}
		if v.guest != nil && v.guest.peer.Name == name {
			if a["enabled"] != false {
				return nil, conflict
			}
			return okay(), d.load(v.raw, false)
		}
		raw, e := policy.SetTarget(v.raw, name, a["enabled"] == true)
		if e != nil {
			return nil, e
		}
		if !d.Host.Review(ctx, "outbound", fmt.Sprintf("%s  %s  enabled=%v", name, fp, a["enabled"])) {
			return nil, auth
		}
		return okay(), d.load(raw, true)
	case "policy":
		raw, e := d.readPolicy()
		if a["action"] == "check" {
			if e != nil {
				return nil, e
			}
			_, e = d.validate(raw)
			return object{"valid": true}, e
		}
		if e != nil {
			_ = d.load(nil, false)
			return nil, e
		}
		if e = d.load(raw, false); e != nil {
			return nil, e
		}
		return object{"generation": d.pol.Inspect().Generation}, nil
	case "resume":
		if !d.paused() || v == nil {
			return nil, policy.ErrPaused
		}
		gen := d.stop.Generation()
		if !d.Host.Review(ctx, "resume", d.Name) {
			return nil, auth
		}
		if !d.indicatorReady() {
			d.register()
			until := time.Now().Add(5 * time.Second)
			for d.ShowIndicator && !d.indicatorReady() && time.Now().Before(until) && ctx.Err() == nil {
				time.Sleep(15 * time.Millisecond)
			}
		}
		if !d.indicatorReady() || d.probe(ctx) != nil {
			return nil, unavailable
		}
		if !d.work.TryLock() {
			return nil, syncBusy
		}
		defer d.work.Unlock()
		if d.syncer == nil || !d.syncer.Healthy() {
			return nil, policy.ErrPaused
		}
		if d.log.CheckWritable() != nil {
			return nil, audit.ErrAudit
		}
		if v.sharing != nil || v.guest != nil {
			if e := d.pol.Repair(v.raw); e != nil {
				return nil, e
			}
		}
		next := *v
		next.sharing = nil
		if next.guest != nil {
			next.pins = maps.Clone(v.pins)
			delete(next.pins, next.guest.peer.Name)
			next.guest = nil
		}
		next.generation = d.pol.Inspect().Generation
		next.ctx, next.cancel = context.WithCancel(d.ctx)
		d.view.Store(&next)
		checks := latch.Checks{NoResiduals: d.residuals.Load() == 0, NoQuarantinedRoots: true, PolicyValid: d.pol.Inspect().Valid, AuditWritable: true, LocalAdminConfirmed: true, IndependentStopReady: true}
		if e := d.stop.Resume(gen, checks); e != nil {
			next.cancel()
			return nil, e
		}
		if e := d.activate(); e != nil {
			d.pause()
			return nil, e
		}
		return okay(), nil
	}
	return nil, p.ErrMethod
}
func (d *daemon) record(entry audit.Entry, stage audit.Stage, err error) error {
	if !d.ready() {
		return audit.ErrAudit
	}
	entry.Stage = stage
	entry.ResultCode = "OK"
	if err != nil {
		entry.ResultCode = string(code(err))
	}
	if _, e := d.log.Append(entry); e != nil {
		d.auditFailed.Store(true)
		d.pause()
		return audit.ErrAudit
	}
	return nil
}
