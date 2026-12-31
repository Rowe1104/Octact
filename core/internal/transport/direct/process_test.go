package direct

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

// Each child owns its store and talks to the coordinator over private pipes.
// Never log a command or reply.
type processCommand struct {
	Op, Network, Name, Peer string
	IP                      netip.Addr
	Host                    config.Host
	Want                    protocol.PeerStatus
	Addr                    netip.AddrPort
}

type processReply struct {
	PID     int
	Fresh   bool
	Token   string
	Addr    netip.AddrPort
	Status  protocol.PeerStatus
	Result  Result
	Outcome string
	Calls   int
	Times   probeTimes
}

type childNode struct {
	t    *testing.T
	cmd  *exec.Cmd
	send *json.Encoder
	recv *json.Decoder
	info processReply
}

func startChild(t *testing.T, dir, name, network string, ip netip.Addr) *childNode {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Bound even a stuck control read. The caller owns the directory so a
	// killed child cannot strand its temporary keys.
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestDirectChild$")
	cmd.Dir = dir
	cmd.Env = []string{"OCTACT_DIRECT_CHILD=1", "GORACE=atexit_sleep_ms=0"}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		if cmd.ProcessState == nil {
			cancel()
			cmd.Wait()
			t.Error("child required forced cleanup")
		}
	})
	n := &childNode{t: t, cmd: cmd, send: json.NewEncoder(in), recv: json.NewDecoder(out)}
	n.info = n.call(processCommand{Op: "open", Name: name, Network: network, IP: ip})
	t.Logf("startup path=%s%s node=%s fresh=%t ns=%d", network, family(ip), name, n.info.Fresh, time.Since(start))
	s := n.info.Status
	if n.info.PID != cmd.Process.Pid || n.info.PID == os.Getpid() || !config.ValidSecret(n.info.Token) ||
		!config.ValidFingerprint(s.NodeID) || s.Name != name || s.Hostname != fmt.Sprintf("test-%d", cmd.Process.Pid) ||
		s.OS != runtime.GOOS || s.Arch != runtime.GOARCH || s.CPUs < 1 || s.Version != protocol.Version ||
		s.EasyTierEnabled || s.EasyTierConnected {
		t.Fatal("wrong child identity or runtime status")
	}
	return n
}

func (n *childNode) call(c processCommand) processReply {
	n.t.Helper()
	var r processReply
	if n.send.Encode(c) != nil || n.recv.Decode(&r) != nil {
		n.t.Fatalf("child failed during %s", c.Op)
	}
	return r
}

func (n *childNode) stop() {
	n.t.Helper()
	n.call(processCommand{Op: "stop"})
	if err := n.cmd.Wait(); err != nil {
		n.t.Fatalf("child did not exit cleanly: %v", err)
	}
}

func processStatus(store *config.Store) protocol.PeerStatus {
	s := snapshot(store)
	s.Hostname = fmt.Sprintf("test-%d", os.Getpid())
	s.Version = protocol.Version
	s.EasyTierEnabled = store.Settings().EasyTierEnabled
	return s
}

// Hold a single authenticated request inside Source to prove overlap without
// sleeps. Its release is independent of the client's cancellation.
type statusGate struct {
	hold, entered, release chan struct{}
	calls                  atomic.Int32
}

func (g *statusGate) source(store *config.Store) Source {
	return func(ctx context.Context) (protocol.PeerStatus, error) {
		g.calls.Add(1)
		select {
		case <-g.hold:
			close(g.entered)
			select {
			case <-g.release:
			case <-ctx.Done():
				return protocol.PeerStatus{}, ctx.Err()
			}
		default:
		}
		return processStatus(store), nil
	}
}

func childTarget(t *testing.T, store *config.Store, c processCommand, network string, ip netip.Addr) Target {
	h, ok := store.Find(c.Peer)
	addr, err := netip.ParseAddrPort(h.LANAddr)
	if !ok || err != nil || h.NodeID != c.Peer || addr.Addr() != ip {
		t.Fatal("invalid pairing")
	}
	// Try the saved authorization against a new endpoint before refreshing.
	if c.Addr.IsValid() {
		addr = c.Addr
	}
	if addr.Addr() != ip || addr.Port() == 0 {
		t.Fatal("unexpected endpoint")
	}
	target := Target{NodeID: h.NodeID, Token: h.Token}
	if network == "tcp" {
		target.TCP = addr
	} else {
		target.QUIC = addr
	}
	return target
}

func childProbe(ctx context.Context, store *config.Store, target Target) processReply {
	got, err := Probe(ctx, store, target)
	r := processReply{Result: got}
	switch {
	case err == nil:
		r.Outcome = "ok"
	case errors.Is(err, context.Canceled):
		r.Outcome = "canceled"
	case errors.Is(err, protocol.ErrAuth):
		r.Outcome = "auth"
	default:
		r.Outcome = "failed"
	}
	return r
}

type pendingProbe struct {
	cancel context.CancelFunc
	result <-chan processReply
}

func beginProbe(t *testing.T, store *config.Store, target Target) pendingProbe {
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	done := make(chan processReply, 1)
	go func() { done <- childProbe(ctx, store, target) }()
	return pendingProbe{cancel, done}
}

func TestDirectChild(t *testing.T) {
	if os.Getenv("OCTACT_DIRECT_CHILD") != "1" {
		return
	}
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	var init processCommand
	if in.Decode(&init) != nil || init.Op != "open" || family(init.IP) == "" ||
		(init.Network != "tcp" && init.Network != "quic") {
		t.Fatal("invalid initialization")
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal("missing child directory")
	}
	store, err := config.Open(files{}, dir)
	if err != nil {
		t.Fatal("open child store")
	}
	if store.Fresh() {
		err = store.Update(func(s *config.Settings) {
			s.Name = init.Name
			s.ListenAddr = netip.AddrPortFrom(init.IP, 0).String()
			s.EasyTierEnabled = false
			s.RelayPeers = nil
		})
	}
	cfg := store.Settings()
	if err != nil || cfg.EasyTierEnabled || len(cfg.RelayPeers) != 0 ||
		config.NodeID(store.Certificate().Certificate[0]) != cfg.NodeID {
		t.Fatal("invalid child settings")
	}
	gate := statusGate{make(chan struct{}, 1), make(chan struct{}), make(chan struct{}), atomic.Int32{}}
	var servers []*Server
	pending := make(map[string]pendingProbe)
	r := processReply{PID: os.Getpid(), Fresh: store.Fresh(), Token: cfg.Token, Status: processStatus(store)}
	for out.Encode(r) == nil {
		var c processCommand
		if in.Decode(&c) != nil {
			t.Fatal("control pipe closed")
		}
		r = processReply{}
		switch c.Op {
		case "listen":
			s, err := Listen(init.Network, netip.AddrPortFrom(init.IP, 0), store, c.Peer, gate.source(store))
			if err != nil {
				t.Fatal("listen")
			}
			servers = append(servers, s)
			r.Addr = s.Addr()
		case "pair":
			if _, err := store.AddManual(c.Host, ""); err != nil {
				t.Fatal("save pairing")
			}
		case "hold":
			gate.hold <- struct{}{}
		case "entered":
			await(t, gate.entered)
		case "release":
			close(gate.release)
		case "begin":
			target := childTarget(t, store, c, init.Network, init.IP)
			if _, ok := pending[c.Peer]; ok {
				t.Fatal("duplicate pending probe")
			}
			pending[c.Peer] = beginProbe(t, store, target)
		case "cancel", "finish":
			p, ok := pending[c.Peer]
			if !ok {
				t.Fatal("missing pending probe")
			}
			if c.Op == "cancel" {
				p.cancel()
			}
			r = await(t, p.result)
			p.cancel()
			delete(pending, c.Peer)
		case "probe":
			r = childProbe(t.Context(), store, childTarget(t, store, c, init.Network, init.IP))
		case "sample":
			r.Times = sampleCold(t, store, childTarget(t, store, c, init.Network, init.IP), c.Want)
		case "rotate":
			if store.Update(func(s *config.Settings) { s.Token = config.Secret() }) != nil {
				t.Fatal("rotate")
			}
			r.Token = store.Settings().Token
		case "calls":
			r.Calls = int(gate.calls.Load())
		case "stop":
			if len(pending) != 0 {
				t.Fatal("unfinished probes")
			}
			ctx, done := context.WithTimeout(t.Context(), 3*time.Second)
			defer done()
			for _, s := range servers {
				if s.Shutdown(ctx) != nil {
					t.Fatal("shutdown")
				}
			}
			if store.Close() != nil || out.Encode(r) != nil {
				t.Fatal("close")
			}
			return
		default:
			t.Fatal("unexpected command")
		}
	}
	t.Fatal("control pipe write")
}
