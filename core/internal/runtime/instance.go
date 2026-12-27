// Package runtime owns a single user instance and its authenticated routes.
package runtime

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/identity"
	"octact/core/internal/ipc"
	"octact/core/internal/latch"
	"octact/core/internal/pathguard"
	"octact/core/internal/policy"
	p "octact/core/internal/protocol"
	"octact/core/internal/providers/guiprov"
	"octact/core/internal/providers/syncprov"
	"octact/core/internal/requests"
	"octact/core/internal/transport"
	"octact/core/ports"
)

type object = p.Object

const (
	unavailable = policy.ErrUnavailable
	ioError     = p.Code("ERR_IO")
	auth        = ipc.ErrAuth
	conflict    = p.Code("ERR_REQUEST_CONFLICT")
)

type Config struct {
	Applications            *Applications
	Host                    ports.Host
	Dir, Name, Version      string
	Headless, ShowIndicator bool
	OutboundOnly            bool
	Advertise               []string
	Indicator               *ipc.Registration
	// Startup receives fixed stage labels only, never identity or request data.
	Startup func(string)
}

func (c Config) stage(name string) {
	if c.Startup != nil {
		c.Startup(name)
	}
}

type instance struct {
	Config
	id      string
	local   ports.LocalIPC
	owner   ports.PeerIdentity
	private pathguard.Private
}

func configure(c Config) (instance, error) {
	var i instance
	if !filepath.IsAbs(c.Dir) || filepath.Clean(c.Dir) != c.Dir || filepath.Dir(c.Dir) == c.Dir || !p.ValidAlias(c.Name) {
		return i, p.ErrParams
	}
	if err := c.Host.Secure(c.Dir); err != nil {
		return i, auth
	}
	exe, err := os.Executable()
	if err != nil {
		return i, unavailable
	}
	i.Config = c
	i.local = c.Host.IPC(c.Dir)
	i.owner, err = i.local.CurrentIdentity()
	if err != nil || !i.owner.Verified {
		return i, auth
	}
	hash := sha256.Sum256([]byte(i.owner.AccountID + "\x00" + c.Dir))
	i.id = hex.EncodeToString(hash[:16])
	i.private = pathguard.Private{Install: filepath.Dir(exe), Config: c.Dir, Credentials: c.Dir, Keys: c.Dir, Pairing: c.Dir, Audit: c.Dir, Requests: c.Dir, Recovery: c.Dir, Staging: i.path("stage")}
	if key, ok := c.Host.(ports.KeyLocation); ok {
		i.private.Keys = key.KeyDirectory()
	}
	return i, nil
}
func (i instance) path(name string) string { return filepath.Join(i.Dir, name) }
func (i instance) readPolicy() ([]byte, error) {
	name := i.path("policy.yaml")
	if i.Host.CheckFile(name) != nil {
		return nil, auth
	}
	st, e := os.Lstat(name)
	if e != nil || !st.Mode().IsRegular() || st.Size() > policy.MaxBytes {
		return nil, p.ErrParams
	}
	f, e := os.Open(name)
	if e != nil {
		return nil, ioError
	}
	defer f.Close()
	now, e := f.Stat()
	if e != nil || !os.SameFile(st, now) {
		return nil, auth
	}
	b, e := io.ReadAll(io.LimitReader(f, policy.MaxBytes+1))
	if e != nil {
		return nil, ioError
	}
	return b, nil
}

type vault [32]byte

func (v vault) Unlock(string, bool) ([32]byte, error) { return v, nil }
func (v vault) derive(label string) []byte {
	h := hmac.New(sha256.New, v[:])
	h.Write([]byte("Octact/v1/" + label))
	return h.Sum(nil)
}

type snapshot struct {
	guest                             *join
	sharing                           *share
	rules                             [32]byte
	defaults, inbound, local, targets []string
	rotate                            int64
	files, days                       int
	pins                              map[string]identity.Peer
	raw                               []byte
	generation                        uint64
	ctx                               context.Context
	cancel                            context.CancelFunc
}
type daemon struct {
	instance
	ctx          context.Context
	ids          *identity.Store
	node         *transport.Node
	stop         *latch.Latch
	log          *audit.Logger
	auditFailed  atomic.Bool
	receipts     io.WriteCloser
	blockedAt    time.Time
	db           *requests.FileStore
	ledger       *requests.Ledger
	pol          policy.Store
	view         atomic.Pointer[snapshot]
	loading      atomic.Bool
	listener     atomic.Pointer[transport.Listener]
	connecting   atomic.Pointer[progress]
	lastPair     atomic.Pointer[pairFailure]
	gate         atomic.Pointer[ipc.Gate]
	indicatorMu  sync.RWMutex
	indicatorPID int
	admin        sync.Mutex
	work         sync.RWMutex
	syncer       *syncprov.Engine
	gui          guiprov.Provider
	started      chan struct{}
	workers      sync.WaitGroup
	invites      ipc.Invitations
	cache        pool
	longSessions
	activity controlledInterval
}

func (d *daemon) initialize() error {
	_, err := os.Lstat(d.path("installed"))
	fresh := os.IsNotExist(err)
	if err != nil && !fresh {
		return ioError
	}
	for _, dir := range []string{"identity", "audit", "stage", "admin", "sent"} {
		if err := d.Host.Secure(d.path(dir)); err != nil {
			return auth
		}
	}
	key, err := d.Host.MasterKey(d.Dir, fresh)
	if err != nil || key == [32]byte{} {
		return auth
	}
	defer clear(key[:])
	// An administrator-supplied root key never directly encrypts a book.
	// Bind all derived storage keys to this installation and OS principal.
	copy(key[:], vault(key).derive("instance/"+d.id))
	if fresh {
		if _, err = os.Lstat(d.path("policy.yaml")); !os.IsNotExist(err) {
			return auth
		}
		if ports.SaveState(d.Host, d.path("policy.yaml"), []byte(initialPolicy)) != nil || ports.SaveState(d.Host, d.path("stop"), []byte("clean\n")) != nil {
			return ioError
		}
	}
	d.ids, err = identity.Open(d.path("identity"), vault(key), fresh, time.Now())
	if err != nil {
		return auth
	}
	d.node, err = transport.New(d.ids, d, d.Name, time.Now)
	if err != nil {
		return err
	}
	if h, ok := d.Host.(ports.GUIHost); ok {
		d.gui.Desktop = h.GUI(d.ctx, d.Headless)
	}
	d.node.Install(p.RuntimeMethods(), d.inbound)
	d.installSessions()
	d.db, err = requests.OpenFileStore(d.Host, d.path("requests"), vault(key).derive("store"), time.Now, fresh)
	if err != nil {
		return err
	}
	d.ledger, err = requests.Open(d.ctx, d.db, time.Now, checkSubject, vault(key).derive("result"))
	if err != nil {
		return err
	}
	if err = d.openReceipts(); err != nil {
		return err
	}
	d.stop, err = latch.Open(d.Host, d.path("stop"), latch.Hooks{Cancel: d.emergency, ClearQueues: func() { d.cache.clear(); d.blockedAt = time.Now() }, Receipt: d.recordEmergency, AuditPause: func(g uint64) {
		if d.log != nil {
			_ = d.log.RecordPauseBestEffort(g, policy.ErrPaused)
		}
	}})
	if err != nil {
		return err
	}
	raw, _ := d.readPolicy()
	c := audit.DefaultConfig(d.path("audit"))
	c.SubjectSalt = vault(key).derive("audit")
	if s, e := policy.Parse(raw); e == nil {
		c.RotateBytes, c.MaxFiles, c.RetainDays = s.Audit()
	}
	c.OnFailure = func(error) { d.auditFailed.Store(true) }
	d.log, err = audit.Open(c)
	if err != nil {
		d.auditFailed.Store(true)
		d.pause()
	}
	if fresh && ports.SaveState(d.Host, d.path("installed"), []byte("1\n")) != nil {
		return ioError
	}
	return nil
}
func (d *daemon) paused() bool { return d.stop.Generation()%2 == 1 }
func (d *daemon) pause() {
	d.stop.Trip()
	if g := d.gate.Load(); g != nil && !d.Headless {
		g.Pause()
	}
}
func (d *daemon) fence() {
	if v := d.view.Load(); v != nil {
		v.cancel()
		v.guest.close(d)
		if v.sharing != nil {
			v.sharing.stop(d)
		}
	}
	d.node.Stop()
	if l := d.listener.Swap(nil); l != nil {
		if v := d.view.Load(); v != nil && v.sharing != nil && v.sharing.mesh != nil {
			d.workers.Go(func() { l.Stop(); l.Wait() })
		} else {
			l.Stop()
			d.workers.Go(l.Wait)
		}
	}
}
func (d *daemon) close() {
	if d.node != nil {
		d.emergency()
	}
	d.workers.Wait()
	if d.jobs != nil {
		d.jobs.Wait()
		d.terms.Wait()
		d.tunnels.Wait()
	}
	if d.syncer != nil {
		d.syncer.Close()
	}
	if d.stop != nil {
		d.stop.Close()
	}
	if d.receipts != nil {
		d.receipts.Close()
	}
	if d.db != nil {
		d.db.Close()
	}
	if d.ids != nil {
		d.ids.Close()
	}
	if d.log != nil {
		d.log.Close()
	}
}
func (d *daemon) ready() bool { return !d.auditFailed.Load() && d.log != nil }
func (d *daemon) probe(ctx context.Context) error {
	c := d.ipcConfig(ports.EndpointStop, ipc.RoleCLI)
	return ipc.ProbeStop(ctx, d.local, c)
}
func (d *daemon) register() {
	if d.OutboundOnly {
		return
	}
	// An inherited launch handle can wake the child before StartIndicator
	// returns. Publish the PID and gate as a pair before classifying API
	// connections, including on resume. Stop connections never take this lock.
	d.indicatorMu.Lock()
	defer d.indicatorMu.Unlock()
	// The instance config is also read by other acceptors. Keep it immutable.
	indicator := d.Indicator
	if d.ShowIndicator {
		launcher, ok := d.Host.(ports.IndicatorLauncher)
		if !ok {
			return
		}
		credentials, verifier, done, err := launcher.StartIndicator(d.ctx, d.id)
		if err != nil {
			return
		}
		indicator = &ipc.Registration{Credentials: credentials, Verifier: verifier, SessionDone: done}
	}
	r := ipc.Registration{Credentials: ports.IndicatorCreds{Generation: 1, Instance: d.id}, SessionDone: d.ctx.Done(), AdminHeadless: d.Headless, NoGraphicalSession: func() bool { return d.Host.Desktop() == "headless" }}
	if indicator != nil && !d.Headless {
		r = *indicator
		r.Credentials.Instance = d.id
	} else if !d.Headless || !r.NoGraphicalSession() {
		return
	}
	r.Probe = d.probe
	r.Emergency = func() {
		if d.ctx.Err() == nil {
			d.pause()
		}
	}
	if g, err := ipc.NewGate(r); err == nil {
		d.gate.Store(g)
		d.indicatorPID = r.Credentials.PID
	}
}

func (d *daemon) indicatorFor(pid int) *ipc.Gate {
	d.indicatorMu.RLock()
	defer d.indicatorMu.RUnlock()
	if pid <= 0 || pid != d.indicatorPID {
		return nil
	}
	return d.gate.Load()
}

func (d *daemon) indicatorReady() bool {
	g := d.gate.Load()
	return !d.OutboundOnly && g != nil && g.Ready()
}
func (d *daemon) activate() error {
	v := d.view.Load()
	if !d.ready() {
		return audit.ErrAudit
	}
	if v == nil || d.paused() {
		return policy.ErrPaused
	}
	st := d.pol.Inspect()
	if st.Enabled && (!d.indicatorReady() || d.probe(d.ctx) != nil) {
		return unavailable
	}
	var guest *identity.Peer
	if v.guest != nil {
		guest = &v.guest.peer
	}
	if err := d.node.ActivateWithGuest(st.Generation, guest); err != nil {
		return err
	}
	if v.sharing != nil {
		d.listener.Store(d.node.ServePrivate(v.ctx, v.sharing.sockets))
	} else if st.Enabled {
		l, err := d.node.Listen(v.ctx, st.Listen)
		if err != nil {
			d.node.Stop()
			return err
		}
		d.listener.Store(l)
	}
	if d.paused() || v.ctx.Err() != nil {
		d.fence()
		return policy.ErrPaused
	}
	return nil
}
func (d *daemon) validate(raw []byte) (*snapshot, error) {
	s, err := policy.Parse(raw)
	if err != nil {
		return nil, err
	}
	v := &snapshot{raw: raw, pins: map[string]identity.Peer{}}
	v.defaults, v.inbound, v.local, v.targets = s.Scopes()
	v.rotate, v.files, v.days = s.Audit()
	v.rules = s.ResourceDigest()
	out := d.node.Peers(false)
	for _, alias := range v.targets {
		peer, ok := out[alias]
		if !ok {
			return nil, policy.ErrTarget
		}
		v.pins[alias] = peer
	}
	return v, nil
}

// The admin mutex serializes publishers. Stop never waits for this mutex,
// work, a provider, a disk-backed book or a pending approval.
func (d *daemon) load(raw []byte, save bool) (err error) {
	return d.configureShare(raw, save, nil, nil)
}
func (d *daemon) configureShare(raw []byte, save bool, s *share, guest *join) (err error) {
	d.loading.Store(true)
	defer d.loading.Store(false)
	d.fence()
	d.cache.clear()
	d.work.Lock()
	defer d.work.Unlock()
	if d.syncer != nil {
		d.syncer.Close()
		d.syncer = nil
	}
	d.view.Store(nil)
	defer func() {
		if err != nil {
			d.pause()
		}
	}()
	v, err := d.validate(raw)
	if err != nil {
		_ = d.pol.Apply(nil)
		return err
	}
	// A failed policy parse latches the outer stop. A repaired snapshot
	// gets a new policy generation but cannot clear that stop.
	effective := raw
	if guest != nil {
		v.guest = guest
		v.pins[guest.peer.Name] = guest.peer
		effective, err = policy.SetTarget(raw, guest.peer.Name, true)
		if err != nil {
			return err
		}
	}
	if s != nil {
		v.sharing = s
		effective, err = policy.Edit(raw, &s.addresses[0], "")
		if err != nil {
			return err
		}
	}
	if err = d.pol.Repair(effective); err != nil {
		return err
	}
	v.generation = d.pol.Inspect().Generation
	v.ctx, v.cancel = context.WithCancel(d.ctx)
	d.view.Store(v)
	d.syncer, err = syncprov.Open(d.Host, &d.pol, d.stop, d.private)
	if err != nil {
		return err
	}
	for fp, peer := range d.node.Peers(true) {
		scopes := slices.DeleteFunc(slices.Clone(peer.Scopes), func(s string) bool { return !slices.Contains(v.inbound, s) })
		if len(scopes) == len(peer.Scopes) {
			continue
		}
		if len(scopes) == 0 {
			err = d.node.Revoke(fp)
		} else {
			_, err = d.node.Grant(fp, peer.Generation, scopes, true)
		}
		if err != nil {
			return err
		}
	}
	if save && ports.SaveState(d.Host, d.path("policy.yaml"), raw) != nil {
		return ioError
	}
	if d.ready() {
		if err = d.log.UpdateLimits(v.rotate, v.files, v.days); err != nil {
			return err
		}
	}
	if !d.paused() {
		if err = d.activate(); err != nil {
			return err
		}
	}
	return nil
}
func (d *daemon) Allow(action, name, fp string, scopes []string, epoch, generation uint64) bool {
	if action == "revoke" || action == "forget" {
		return true
	}
	v := d.view.Load()
	if v == nil || d.paused() || !d.ready() || v.generation != epoch || v.ctx.Err() != nil {
		return false
	}
	st := d.pol.Inspect()
	switch action {
	case "activate", "pair":
		return true
	case "outbound":
		peer, ok := v.pins[name]
		return ok && peer.FP == fp && peer.Generation == generation
	case "listen":
		return !d.OutboundOnly && st.Enabled && (st.Listen == name || v.sharing != nil && slices.Contains(v.sharing.addresses, name))
	case "grant", "approve", "invite", "inbound":
		if d.OutboundOnly {
			return false
		}
		if v.sharing != nil && action == "inbound" && !v.sharing.authorized(fp) {
			return false
		}
		if !st.Enabled && action != "grant" {
			return false
		}
		for _, scope := range scopes {
			if !slices.Contains(v.inbound, scope) {
				return false
			}
		}
		return true
	}
	return false
}
