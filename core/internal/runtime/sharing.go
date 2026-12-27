package runtime

import (
	"context"
	"crypto/rand"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"octact/core/internal/identity"
	"octact/core/internal/ipc"
	"octact/core/internal/policy"
	p "octact/core/internal/protocol"
	"octact/core/internal/transport"
)

func (d *daemon) LAN() transport.LANHost { h, _ := d.Host.(transport.LANHost); return h }

type approvalTiming struct{ shown, decision atomic.Int64 }
type share struct {
	timing    *approvalTiming
	mode      string
	until     time.Time
	addresses []string
	sockets   []transport.PrivateSocket
	mesh      transport.Overlay
	approved  atomic.Pointer[string]
	once      sync.Once
}

func (s *share) authorized(fp string) bool { v := s.approved.Load(); return v != nil && *v == fp }
func (s *share) stop(d *daemon) {
	s.once.Do(func() {
		d.workers.Go(func() {
			for _, l := range s.sockets {
				l.Close()
			}
			if s.mesh != nil {
				s.mesh.Close()
			}
		})
	})
}

type progress struct {
	cancel context.CancelFunc
	state  atomic.Value
}
type join struct {
	status           statusGroup
	pairMS, reviewMS int64
	peer             identity.Peer
	mesh             transport.Overlay
	once             sync.Once
}

func (j *join) close(d *daemon) {
	if j != nil && j.mesh != nil {
		j.once.Do(func() { d.workers.Go(j.mesh.Close) })
	}
}

func (d *daemon) emergency() {
	d.fence()
	if c := d.connecting.Load(); c != nil {
		c.cancel()
	}
}

func (d *daemon) networkState() string {
	if d.paused() {
		return ""
	}
	if c := d.connecting.Load(); c != nil {
		return c.state.Load().(string)
	}
	if v := d.view.Load(); v != nil && v.sharing != nil {
		return v.sharing.mode
	}
	if v := d.view.Load(); v != nil && v.guest != nil && v.ctx.Err() == nil {
		return "paired"
	}
	return ""
}
func (d *daemon) beginNetwork(parent context.Context, state string) (context.Context, *progress, error) {
	ctx, cancel := context.WithCancel(parent)
	c := &progress{cancel: cancel}
	c.state.Store(state)
	if !d.connecting.CompareAndSwap(nil, c) {
		cancel()
		return nil, nil, syncBusy
	}
	d.lastPair.Store(nil)
	return ctx, c, nil
}
func (d *daemon) endNetwork(c *progress) {
	c.cancel()
	d.connecting.CompareAndSwap(c, nil)
}

func (d *daemon) DialOverlay(ctx context.Context, name, pin, endpoint string) (transport.PrivateConnection, error) {
	if endpoint != transport.OverlayAddress || ctx.Err() != nil {
		return nil, transport.OverlayUnreachable
	}
	// A candidate operates on its own overlay until both parties approve.
	if r, ok := ctx.Value(pinKey{}).(*confirmation); ok && r.joined != nil && r.pin == pin && r.joined.peer.Name == name {
		return r.joined.mesh.DialPair(ctx)
	}
	v := d.view.Load()
	if v == nil || v.ctx.Err() != nil || v.guest == nil || v.guest.peer.Name != name || v.guest.peer.FP != pin || v.guest.mesh == nil || d.paused() {
		return nil, transport.OverlayUnreachable
	}
	return v.guest.mesh.Dial(ctx)
}

// Leave a short window for NAT rebinding or a changed relay. No business
// call is sent or retried by this observer.
func (d *daemon) watchPeer(ctx context.Context, m transport.Overlay, onLost func()) {
	d.workers.Go(func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		misses := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				check, end := context.WithTimeout(ctx, 2*time.Second)
				visible := m.PeerVisible(check)
				end()
				if visible {
					misses = 0
					continue
				}
				misses++
				if misses >= 6 && d.connecting.Load() == nil {
					if ctx.Err() == nil {
						onLost()
					}
					return
				}
			}
		}
	})
}

// Permit a brief authenticated reconnect, then remove both the in-memory
// policy exception and the network if no live session took ownership.
func (d *daemon) watchGuest(active *snapshot, in bool) {
	d.workers.Go(func() {
		last := time.Now()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-active.ctx.Done():
				return
			case <-ticker.C:
				if d.node.GuestConnected(in) {
					last = time.Now()
					continue
				}
				if time.Since(last) < 30*time.Second || d.connecting.Load() != nil {
					continue
				}
				d.admin.Lock()
				if d.view.Load() == active && !d.paused() && !d.node.GuestConnected(in) && d.connecting.Load() == nil {
					_ = d.load(active.raw, false)
					d.admin.Unlock()
					return
				}
				d.admin.Unlock()
			}
		}
	})
}

type offerKey struct{}
type confirmation struct {
	ticket
	progress *progress
	joined   *join
}

func (d *daemon) pairGuest(parent context.Context, name, uri string, prior *snapshot) (result object, failure error) {
	t, e := readTicket(uri, time.Now())
	if e != nil {
		return nil, e
	}
	if t.mode != "manual" {
		var cancel context.CancelFunc
		parent, cancel = context.WithDeadline(parent, t.until)
		defer cancel()
	}
	ctx, c, e := d.beginNetwork(parent, "offering")
	if e != nil {
		return nil, e
	}
	defer d.endNetwork(c)
	var progress *transport.PairProgress
	if t.mode == "cross" {
		ctx, progress = transport.TrackPair(ctx)
		defer func() {
			if failure != nil {
				d.rememberPair(progress.Failure(failure))
			}
		}()
	}
	request := &confirmation{ticket: t, progress: c}
	ctx = context.WithValue(ctx, pinKey{}, request)
	if t.mode == "manual" {
		if e = d.node.Pair(ctx, name, t.uri); e != nil {
			return nil, e
		}
		peer := d.node.Peers(false)[name]
		if peer.FP != t.pin {
			return nil, auth
		}
		return object{"node_id": t.pin, "scopes": peer.Scopes}, nil
	}
	if prior == nil || prior.sharing != nil || prior.ctx.Err() != nil || prior.guest != nil && (prior.guest.peer.Name != name || prior.guest.peer.FP != t.pin) {
		return nil, syncBusy
	}
	// An explicit outbound confirmation applies only to this session.
	// Validate capacity before any network traffic. Never save this target.
	if _, e = policy.SetTarget(prior.raw, name, true); e != nil {
		return nil, e
	}
	published := false
	defer func() {
		if !published {
			request.joined.close(d)
		}
	}()
	pairStart := time.Now()
	peer, e := d.node.PairGuest(ctx, name, t.uri, t.mode == "cross")
	if e != nil {
		return nil, e
	}
	progress.Activating()
	d.admin.Lock()
	defer d.admin.Unlock()
	if ctx.Err() != nil || prior.ctx.Err() != nil || d.view.Load() != prior || d.paused() || peer.FP != t.pin {
		return nil, conflict
	}
	if request.joined == nil {
		request.joined = &join{}
	}
	request.joined.peer = peer
	request.joined.pairMS = time.Since(pairStart).Milliseconds()
	if e = d.configureShare(prior.raw, false, nil, request.joined); e != nil {
		return nil, e
	}
	active := d.view.Load()
	if ctx.Err() != nil || active.ctx.Err() != nil || d.paused() {
		_ = d.load(prior.raw, false)
		return nil, p.Code("ERR_CANCELLED")
	}
	published = true
	// A queued cancellation must see the newly published guest, not the
	// no-longer-effective setup context.
	d.connecting.CompareAndSwap(c, nil)
	d.watchGuest(active, false)
	if m := request.joined.mesh; m != nil {
		d.watchPeer(active.ctx, m, func() {
			d.admin.Lock()
			defer d.admin.Unlock()
			if d.view.Load() == active && !d.paused() {
				_ = d.load(prior.raw, false)
			}
		})
	}
	return object{"node_id": peer.FP, "scopes": peer.Scopes}, nil
}

const crossWarning = "将联系第三方 EasyTier 共享节点及 STUN 服务，可能经第三方中继。第三方可见公网地址、连接时间等元数据。仅限可信双方使用。"

func (d *daemon) Confirm(ctx context.Context, alias string) (string, error) {
	r, ok := ctx.Value(pinKey{}).(*confirmation)
	if !ok {
		return "", auth
	}
	detail := alias + " " + r.pin
	if r.mode != "manual" {
		detail = "请通过独立渠道核对双方完整指纹。\n本机 " + d.ids.Fingerprint() + "\n对方 " + detail
	}
	if r.mode == "cross" {
		detail += "\n跨网 · " + crossWarning
	}
	if r.mode == "manual" && (d.ShowIndicator || d.OutboundOnly) {
		q, _ := url.ParseQuery(strings.TrimPrefix(r.uri, invitationPrefix))
		detail += "\n手动邀请 · 请确认私网端点 " + strings.Join(q["ep"], ", ")
	}
	if r.mode == "lan" {
		detail += "\n局域网 · 仅使用邀请中的私网地址"
	}
	if r.mode != "manual" {
		detail += "\n确认此主机身份，批准后仅本轮放行只读连接？旧的临时连接将断开。"
	}
	// The Unix headless verifier reads one canonical TTY line. Keep the
	// entire disclosure and fingerprint in that line for an exact comparison.
	if d.Headless {
		detail = strings.ReplaceAll(detail, "\n", " · ")
	}
	review := time.Now()
	if !d.Host.Review(ctx, "pair", detail) || ctx.Err() != nil {
		return "", auth
	}
	if r.mode == "cross" {
		reviewMS := time.Since(review).Milliseconds()
		r.progress.state.Store("joining")
		transport.PairJoining(ctx)
		m, e := transport.OpenOverlay(ctx, r.seed, false)
		if e != nil {
			return "", e
		}
		r.joined = &join{reviewMS: reviewMS, peer: identity.Peer{Name: alias, FP: r.pin}, mesh: m}
		if d.paused() || ctx.Err() != nil {
			return "", auth
		}
	}
	r.progress.state.Store("approval")
	return r.pin, nil
}

// Prepare without holding admin or work. Recheck the exact policy snapshot
// before publishing. Never write the temporary server setting to disk.
func (d *daemon) offer(parent context.Context, ch *ipc.Channel, v *snapshot, mode string) (object, error) {
	ctx, c, e := d.beginNetwork(parent, "joining")
	if e != nil {
		return nil, e
	}
	defer d.endNetwork(c)
	if v == nil || v.ctx.Err() != nil || v.guest != nil || v.sharing == nil && d.pol.Inspect().Enabled || !d.indicatorReady() || d.probe(ctx) != nil {
		return nil, unavailable
	}
	if _, pending := d.node.Pending(); pending {
		return nil, syncBusy
	}
	s := &share{mode: mode, timing: new(approvalTiming)}
	t := ticket{mode: mode}
	defer func() {
		if next := d.view.Load(); next == nil || next.sharing != s || next.ctx.Err() != nil {
			s.stop(d)
		}
	}()
	switch mode {
	case "lan":
		s.sockets = transport.LANSockets(d.LAN())
	case "cross":
		rand.Read(t.seed[:])
		s.mesh, e = transport.OpenOverlay(ctx, t.seed, true)
		if e != nil {
			return nil, e
		}
		l, e := s.mesh.Listen()
		if e != nil {
			return nil, e
		}
		s.sockets = []transport.PrivateSocket{l}
	default:
		return nil, p.ErrParams
	}
	if len(s.sockets) == 0 {
		return nil, transport.OverlayUnreachable
	}
	for _, l := range s.sockets {
		s.addresses = append(s.addresses, l.Addr().String())
	}
	d.admin.Lock()
	if d.view.Load() != v || d.paused() || ctx.Err() != nil || !d.indicatorReady() {
		d.admin.Unlock()
		return nil, conflict
	}
	if _, pending := d.node.Pending(); pending {
		d.admin.Unlock()
		return nil, syncBusy
	}
	// Use the exact whole-second deadline encoded in the signed ticket.
	t.until = time.Now().Add(5 * time.Minute).Truncate(time.Second)
	s.until = t.until
	e = d.configureShare(v.raw, false, s, nil)
	active := d.view.Load()
	d.admin.Unlock()
	if e != nil {
		return nil, e
	}
	grant := []string{"readonly"}
	show := context.WithValue(context.WithValue(ctx, inviteKey{}, ch), offerKey{}, t)
	if e = d.node.InviteGuest(show, s.addresses); e != nil || ctx.Err() != nil || active.ctx.Err() != nil {
		if e == nil {
			e = p.Code("ERR_CANCELLED")
		}
		d.admin.Lock()
		defer d.admin.Unlock()
		if d.view.Load() == active {
			_ = d.load(v.raw, false)
		}
		return nil, e
	}
	d.admin.Lock()
	d.connecting.CompareAndSwap(c, nil)
	if ctx.Err() != nil || active.ctx.Err() != nil || d.view.Load() != active {
		if d.view.Load() == active && !d.paused() {
			_ = d.load(v.raw, false)
		}
		d.admin.Unlock()
		return nil, p.Code("ERR_CANCELLED")
	}
	d.admin.Unlock()
	d.workers.Go(func() {
		timer := time.NewTicker(time.Second)
		defer timer.Stop()
		for {
			select {
			case <-active.ctx.Done():
				return
			case <-timer.C:
				if s.approved.Load() != nil {
					return
				}
				if time.Now().Before(t.until) && d.node.Offering() {
					continue
				}
				d.admin.Lock()
				if d.view.Load() == active && s.approved.Load() == nil && !d.paused() {
					_ = d.load(v.raw, false)
				}
				d.admin.Unlock()
				return
			}
		}
	})
	return object{"expires_at": timestamp(t.until), "scopes": grant}, nil
}
