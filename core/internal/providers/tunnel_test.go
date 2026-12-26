package providers_test

import (
	"context"
	"encoding/json"
	"io"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/internal/policy"
	"octact/core/internal/protocol"
	"octact/core/internal/providers/procprov"
	"octact/core/internal/providers/ptyprov"
	"octact/core/internal/providers/tunnelprov"
	"octact/core/ports"
)

// A pair of full-duplex links with independent FIN in each direction.
type link struct {
	*io.PipeReader
	*io.PipeWriter
}

func (l link) CloseWrite() error { return l.PipeWriter.Close() }

func (l link) Close() error { l.PipeReader.Close(); return l.CloseWrite() }

func pair() (link, link) {
	a, b := io.Pipe()
	c, d := io.Pipe()
	return link{a, d}, link{c, b}
}

type listener struct {
	incoming chan ports.Stream
	once     sync.Once
	closed   chan struct{}
}

func (l *listener) Close() error { l.once.Do(func() { close(l.closed) }); return nil }

func (l *listener) Accept() (ports.Stream, error) {
	select {
	case <-l.closed:
		return nil, os.ErrClosed
	case c := <-l.incoming:
		return c, nil
	}
}

func (l *listener) stopped() bool {
	select {
	case <-l.closed:
		return true
	default:
		return false
	}
}

func (l *listener) connect() link {
	a, b := pair()
	l.incoming <- a
	return b
}

type network struct {
	ports        map[uint16]*listener
	destinations chan link
	reject       atomic.Bool
}

func newNetwork() *network {
	return &network{ports: map[uint16]*listener{}, destinations: make(chan link, 32)}
}

func (n *network) Listen(_ context.Context, port uint16) (ports.Listener, error) {
	if prior := n.ports[port]; prior != nil && !prior.stopped() {
		return nil, os.ErrExist
	}
	l := &listener{incoming: make(chan ports.Stream), closed: make(chan struct{})}
	n.ports[port] = l
	return l, nil
}

func (n *network) Dial(ctx context.Context, addr netip.AddrPort) (ports.Stream, error) {
	if addr.String() != "127.0.0.1:9000" || n.reject.Load() {
		return nil, os.ErrPermission
	}
	a, b := pair()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case n.destinations <- a:
		return b, nil
	}
}

func open(port int) object {
	return object{"destination": object{"ip": "127.0.0.1", "port": 9000}, "local_port": port}
}

func exchange(t *testing.T, a, b link) {
	t.Helper()
	for _, dir := range [][2]link{{a, b}, {b, a}} {
		done := make(chan error, 1)
		go func() { _, err := dir[0].Write([]byte("二进制\x00\xff")); dir[0].CloseWrite(); done <- err }()
		data, err := io.ReadAll(dir[1])
		if err != nil || string(data) != "二进制\x00\xff" || <-done != nil {
			t.Fatal("half-close", err)
		}
	}
}

func TestTunnelPolicyLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		n := newNetwork()
		p := tunnelprov.New(n, true, f.alarm)
		f.call(tunnelprov.New(n, false, f.alarm), f.s, "tunnel.open", open(8080), policy.ErrScope)
		for _, tc := range []struct {
			host string
			port int
		}{
			{"127.0.0.1", 9001}, {"127.0.0.1", 7680}, {"::ffff:127.0.0.1", 7680}, {"fd00:ec2::254", 80}, {"169.254.169.254", 80}, {"1.1.1.1", 80}, {"localhost", 80}, {"fe80::1", 80}, {"ff02::1", 80},
		} {
			req := open(8000)
			req["destination"] = object{"ip": tc.host, "port": tc.port}
			f.call(p, f.s, "tunnel.open", req, policy.ErrTarget)
		}
		f.call(p, f.s, "tunnel.open", open(9000), policy.ErrTarget)
		// A missing transport cannot silently reroute to the controller.
		out := f.bind(t.Context(), "alice", policy.Outbound)
		if out.Local() {
			t.Fatal("direction")
		}
		f.call(p, out, "tunnel.open", open(8080), policy.ErrUnavailable)
		var id any
		for i := range 4 {
			port := 8000 + i
			id = f.call(p, f.s, "tunnel.open", open(port), nil)["tunnel_id"]
			if i == 0 {
				inbound := f.bind(f.ctx, "peer", policy.Inbound)
				req := open(8011)
				req["destination"] = object{"ip": "127.0.0.1", "port": 8000}
				f.call(p, inbound, "tunnel.open", req, policy.ErrTarget)
				f.call(p, f.s, "tunnel.open", open(port), protocol.Code("ERR_BUSY"))
				c := n.ports[uint16(port)].connect()
				exchange(t, c, <-n.destinations)
				synctest.Wait()
			}
			for range 4 {
				n.ports[uint16(port)].connect()
				<-n.destinations
			}
			extra := n.ports[uint16(port)].connect()
			if _, err := extra.Read(make([]byte, 1)); err == nil {
				t.Fatal("fifth connection")
			}
		}
		f.call(p, f.s, "tunnel.open", open(8010), protocol.ErrLimit)
		f.call(p, f.other, "tunnel.close", object{"tunnel_id": id}, policy.ErrScope)
		if len(f.call(p, f.s, "tunnel.list", object{}, nil)["items"].([]object)) != 4 {
			t.Fatal("quota")
		}
		if len(f.call(p, f.other, "tunnel.list", object{}, nil)["items"].([]object)) != 0 {
			t.Fatal("foreign tunnel")
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		for _, l := range n.ports {
			if !l.stopped() {
				t.Fatal("idle listener")
			}
		}
		f.call(p, f.s, "tunnel.close", object{"tunnel_id": id}, policy.ErrUnavailable)
		id = f.call(p, f.s, "tunnel.open", open(8000), nil)["tunnel_id"]
		for range 59 {
			time.Sleep(30 * time.Second)
			exchange(t, n.ports[8000].connect(), <-n.destinations)
		}
		time.Sleep(30 * time.Second)
		synctest.Wait()
		f.call(p, f.s, "tunnel.close", object{"tunnel_id": id}, policy.ErrUnavailable)
		if !n.ports[8000].stopped() {
			t.Fatal("absolute expiry")
		}
	})
}

type bridge struct {
	t      *testing.T
	target *tunnelprov.Provider
	remote *policy.Session
	local  *network
	last   chan []byte
}

func (b *bridge) Open(ctx context.Context, raw []byte) (string, error) {
	r, err := b.target.Run(ctx, b.remote, raw)
	if err != nil {
		return "", err
	}
	return r["tunnel_id"].(string), nil
}

func (b *bridge) Attach(_ context.Context, raw []byte) (ports.Stream, error) {
	a, c := pair()
	b.last <- raw
	if err := b.target.Attach(b.remote, raw, a); err != nil {
		return nil, err
	}
	var status [1]byte
	if _, err := io.ReadFull(c, status[:]); err != nil || status[0] != 1 {
		c.Close()
		return nil, protocol.ErrStream
	}
	return c, nil
}

func (b *bridge) Close(ctx context.Context, _ string) error {
	if !b.local.ports[8011].stopped() {
		b.t.Error("remote close before listener")
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestTunnelAttachmentAndRemoteTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		a, b := newNetwork(), newNetwork()
		in := f.bind(f.ctx, "peer", policy.Inbound)
		out := f.bind(f.ctx, "alice", policy.Outbound)
		target := tunnelprov.New(b, false, f.alarm)
		peer := &bridge{t, target, in, a, make(chan []byte, 4)}
		controller := tunnelprov.NewController(a, true, f.alarm, func(*policy.Session) ports.TunnelPeer { return peer })
		id := f.call(controller, out, "tunnel.open", open(8011), nil)["tunnel_id"]
		if len(b.ports) != 0 {
			t.Fatal("inbound listener")
		}
		c := a.ports[8011].connect()
		exchange(t, c, <-b.destinations)
		raw := <-peer.last
		for _, s := range []*policy.Session{in, f.other, f.bind(t.Context(), "other", policy.Inbound)} {
			stream, _ := pair()
			if target.Attach(s, raw, stream) != protocol.ErrStream {
				t.Fatal("replay or foreign attach")
			}
		}
		b.reject.Store(true)
		c = a.ports[8011].connect()
		if _, err := c.Read(make([]byte, 1)); err == nil {
			t.Fatal("failed dial accepted")
		}
		var first, second object
		json.Unmarshal(raw, &first)
		json.Unmarshal(<-peer.last, &second)
		if first["stream"] == second["stream"] {
			t.Fatal("stream reuse")
		}
		f.call(controller, out, "tunnel.close", object{"tunnel_id": id}, protocol.Code("ERR_TIMEOUT"))
		if !a.ports[8011].stopped() {
			t.Fatal("listener restored")
		}
		if <-f.alarms != id {
			t.Fatal("unobserved timeout")
		}
		f.cancel()
		synctest.Wait()
	})
}

func TestAllLeasesReclaimed(t *testing.T) {
	for _, reason := range []string{"disconnect", "owner-exit", "revoke", "reload", "pause"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := setup(t)
				h := &host{}
				n := newNetwork()
				jobs := procprov.New(h, "/work", f.alarm)
				terms := ptyprov.New(h, "/work", f.alarm)
				tunnels := tunnelprov.New(n, true, f.alarm)
				pid := f.call(jobs, f.s, "process.launch", launch(), nil)["process_id"]
				tid := f.call(terms, f.s, "pty.open", terminal(), nil)["pty_id"]
				lid := f.call(tunnels, f.s, "tunnel.open", open(8010), nil)["tunnel_id"]
				c := n.ports[8010].connect()
				dst := <-n.destinations
				switch reason {
				case "revoke":
					close(f.revoked)
				case "owner-exit":
					close(f.ownerDone)
				case "pause":
					if err := f.stop.Pause(); err != nil {
						t.Fatal(err)
					}
				case "reload":
					if err := f.store.Apply(f.data); err != nil {
						t.Fatal(err)
					}
				default:
					f.cancel()
				}
				synctest.Wait()
				if h.live.Load() != 0 || !n.ports[8010].stopped() {
					t.Fatal("residual resources")
				}
				for _, s := range []link{c, dst} {
					if _, err := s.Read(make([]byte, 1)); err == nil {
						t.Fatal("stream live")
					}
				}
				if reason == "pause" {
					f.call(jobs, f.s, "process.list", object{}, policy.ErrPaused)
					return
				}
				fresh := f.bind(t.Context(), "alice", policy.Local)
				f.call(jobs, fresh, "process.kill", object{"process_id": pid}, policy.ErrUnavailable)
				f.call(terms, fresh, "pty.close", object{"pty_id": tid}, policy.ErrUnavailable)
				f.call(tunnels, fresh, "tunnel.close", object{"tunnel_id": lid}, policy.ErrUnavailable)
			})
		})
	}
}
