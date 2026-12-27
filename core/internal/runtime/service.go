package runtime

import (
	"context"
	"io"
	"os"
	"sync"
	"time"

	"octact/core/internal/identity"
	"octact/core/internal/ipc"
	p "octact/core/internal/protocol"
	"octact/core/ports"
)

func (i instance) ipcConfig(ep ports.IPCEndpoint, role ipc.Role) ipc.Config {
	return ipc.Config{Instance: i.id, Endpoint: ep, Link: ipc.LinkA, Role: role, Peer: ipc.RoleDaemon, Authorize: func(peer ports.PeerIdentity, _ ipc.Role) bool {
		return peer.Verified && peer.AccountID == i.owner.AccountID
	}}
}
func Serve(ctx context.Context, c Config) error {
	c.stage("service-config")
	i, err := configure(c)
	if err != nil {
		return err
	}
	c.stage("service-lock")
	lock, won, err := i.local.AcquireLock(i.id)
	if err != nil || !won {
		return syncBusy
	}
	defer lock.Release()
	ctx, cancel := context.WithCancel(ctx)
	d := &daemon{instance: i, ctx: ctx, started: make(chan struct{})}
	defer d.close()
	defer cancel()
	c.stage("service-initialize")
	if err = d.initialize(); err != nil {
		return err
	}
	// Publish stop before either management or business endpoints. Even
	// damaged policy can only reach management over the authenticated ACL.
	endpoints := []ports.IPCEndpoint{ports.EndpointStop, ports.EndpointAPI, ports.EndpointAdmin}
	for _, ep := range endpoints {
		c.stage("listen-" + string(ep))
		l, e := i.local.Listen(i.id, ep)
		if e != nil {
			return unavailable
		}
		defer l.Close()
		for range 4 {
			d.workers.Go(func() { d.accept(l) })
		}
		if ep == ports.EndpointAPI {
			c.stage("indicator-register")
			d.register()
			if c.ShowIndicator {
				if d.gate.Load() == nil {
					c.stage("indicator-registration-failed")
					d.pause()
					return unavailable
				}
				c.stage("indicator-watch")
				until := time.Now().Add(5 * time.Second)
				for !d.indicatorReady() && time.Now().Before(until) && ctx.Err() == nil {
					time.Sleep(15 * time.Millisecond)
				}
				if !d.indicatorReady() {
					d.pause()
					return unavailable
				}
				c.stage("indicator-ready")
			}
			c.stage("policy-activate")
			raw, _ := i.readPolicy()
			_ = d.load(raw, false) // retained repair mode is observable through inspect
		}
	}
	c.stage("service-ready")
	close(d.started)
	probe := time.NewTicker(time.Second)
	defer probe.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-probe.C:
			if listener := d.listener.Load(); listener != nil {
				select {
				case <-listener.Done():
					if listener == d.listener.Load() && !d.loading.Load() {
						d.pause()
					}
					continue
				default:
				}
				check, end := context.WithTimeout(ctx, 500*time.Millisecond)
				err := d.probe(check)
				end()
				if err != nil && ctx.Err() == nil {
					d.pause()
				}
			}
		case <-tick.C:
			if !d.paused() && (!d.ready() || d.listener.Load() != nil && !d.indicatorReady()) {
				d.pause()
			}
		}
	}
}
func (d *daemon) accept(l ports.IPCListener) {
	for d.ctx.Err() == nil {
		c, e := l.Accept(d.ctx)
		if e != nil {
			if d.ctx.Err() == nil {
				time.Sleep(time.Millisecond * 5)
			}
			continue
		}
		d.workers.Go(func() {
			cfg := d.ipcConfig(c.Endpoint(), ipc.RoleDaemon)
			cfg.Peer = ipc.RoleCLI
			cfg.AcceptMCP = c.Endpoint() == ports.EndpointAPI
			cfg.Pause = d.pause
			cfg.Invitations = &d.invites
			if c.Endpoint() == ports.EndpointAPI {
				if gate := d.indicatorFor(c.Peer().PID); gate != nil {
					cfg.Peer = ipc.RoleDesktop
					cfg.Indicator = gate
				}
			}
			if c.Endpoint() != ports.EndpointStop && cfg.Indicator == nil {
				select {
				case <-d.started:
				case <-d.ctx.Done():
					c.Close()
					return
				}
			}
			m, e := ipc.Open(d.ctx, c, cfg)
			if e != nil {
				return
			}
			defer m.Close()
			if m.MCP() {
				defer d.cache.discard(m)
			}
			var wg sync.WaitGroup
			defer wg.Wait()
			for {
				ch, e := m.Accept(d.ctx)
				if e != nil {
					return
				}
				wg.Go(func() {
					if d.handle(m, ch) != nil {
						m.Close()
					}
				})
			}
		})
	}
}
func (d *daemon) handle(m *ipc.Mux, ch *ipc.Channel) error {
	req := ch.Request
	var res object
	var err error
	var id any
	switch req["op"] {
	case "admin":
		id = req["request_id"]
		res, err = d.manage(ch.Context(), ch)
	case "hosts":
		id = req["id"]
		if !m.MCP() {
			m = nil
		}
		res, err = d.hosts(m)
	case "call":
		rpc := req["rpc"].(object)
		id = rpc["id"]
		res, err = d.call(m, ch, rpc, text(req, "target"))
	default:
		return p.ErrMethod
	}
	return ch.Send(reply(id, res, err))
}
func (d *daemon) call(m *ipc.Mux, ch *ipc.Channel, rpc object, target string) (object, error) {
	ctx := ch.Context()
	if m.MCP() {
		ctx = context.WithValue(ctx, ownerKey{}, m)
	}
	payload := rpc["params"].(object)["payload"].(object)
	var s stream
	if rpc["method"] == "gui.capture" {
		return d.capture(ctx, ch, rpc, target)
	}
	follow := rpc["method"] == "log.tail" && payload["stream"] != nil
	if follow {
		if err := ch.Send(object{"op": "stream"}); err != nil {
			return nil, err
		}
		e, err := ch.Receive(ctx)
		if err != nil || !e.End {
			return nil, p.ErrStream
		}
		s.write = ch.Chunk
	}
	if rpc["method"] == "sync.apply" {
		deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
		first, e := ch.Receive(deadline)
		cancel()
		if e != nil || first.Message["op"] != "blob" {
			return nil, p.ErrStream
		}
		ended := false
		s.read = func(ctx context.Context) ([]byte, error) {
			if ended {
				return nil, io.EOF
			}
			e, err := ch.Receive(ctx)
			if err != nil {
				return nil, err
			}
			if e.End {
				ended = true
				return nil, io.EOF
			}
			return e.Data, nil
		}
		// Drain an already offered upload on a policy failure so the caller
		// receives its actual error instead of racing a write to a closed pipe.
		defer func() {
			if !ended && !d.paused() {
				drain, end := context.WithTimeout(ctx, 2*time.Second)
				defer end()
				for {
					if _, err := s.read(drain); err != nil {
						return
					}
				}
			}
		}()
	}
	res, err := d.dispatch(ctx, identity.Peer{}, target, rpc, s)
	if follow && err == nil {
		err = ch.End()
	}
	return res, err
}

// Startup competition is separate from the daemon's lifetime lock.
// Waiters only probe the authenticated API, and never spawn a second owner.
func (i instance) ensure(ctx context.Context) error {
	ready := func(ctx context.Context) bool {
		c, err := i.local.Dial(ctx, i.id, ports.EndpointAPI)
		if err != nil {
			return false
		}
		m, e := ipc.Open(ctx, c, i.ipcConfig(ports.EndpointAPI, ipc.RoleCLI))
		if e != nil {
			return false
		}
		m.Close()
		return true
	}
	if ready(ctx) {
		return nil
	}
	lock, won, e := i.local.AcquireLock(i.id)
	if e != nil {
		return unavailable
	}
	if won {
		lock.Release()
		launch, e := i.Host.Lock(i.path("startup.lock"))
		if e == nil {
			defer launch.Close()
			if !ready(ctx) {
				exe, e := os.Executable()
				if e != nil {
					return unavailable
				}
				null, e := os.OpenFile(os.DevNull, os.O_RDWR, 0)
				if e != nil {
					return unavailable
				}
				defer null.Close()
				proc, e := os.StartProcess(exe, []string{exe, "daemon", "--instance-dir", i.Dir, "--name", i.Name}, &os.ProcAttr{Files: []*os.File{null, null, null}})
				if e != nil {
					return unavailable
				}
				proc.Release()
			}
		}
	}
	wait, end := context.WithTimeout(ctx, 5*time.Second)
	defer end()
	for delay := 10 * time.Millisecond; !ready(wait); delay = min(delay*2, 200*time.Millisecond) {
		select {
		case <-wait.Done():
			return unavailable
		case <-time.After(delay):
		}
	}
	return nil
}
