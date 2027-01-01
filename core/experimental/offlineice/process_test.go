//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/node"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

// Synthetic platform in a fresh private instance. No OS operations supplied
// beyond the minimal config and status fixture used by the P2 tests.
type host struct {
	ports.Host
	afterPairing func()
}

func (host) Target() (string, string) { return "linux", "amd64" }
func (host) Secure(dir string) error  { return os.MkdirAll(dir, 0700) }
func (host) CheckFile(string) error   { return nil }
func (host) Lock(path string) (io.Closer, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
}

func (h host) Replace(tmp, path string) error {
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if h.afterPairing != nil && filepath.Base(path) == "pairings-v3.json" {
		h.afterPairing()
	}
	return nil
}
func (host) Desktop() string { return "headless" }
func (host) Overview(string) (uint64, uint64, uint64, uint64, error) {
	return 1024, 512, 4096, 2048, nil
}

type setup struct {
	Plan    approval
	Offer   []byte
	Observe *observer
}
type start struct {
	Answer       []byte
	Budget       time.Duration
	Cancel       bool
	Abort        bool
	WrongSelf    bool
	DelayReceipt bool
}
type result struct {
	Sent, Checks, Data, Filtered, Rejected, Overlap int64
	Bound, Closed                                   bool
	Probes                                          int64
}
type event struct {
	Stage string
	Bound addr
	Card  []byte
	Stats result
}

func outcome(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return errCancelled.Error()
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, errBlocked):
		return errBlocked.Error()
	case errors.Is(err, errMissingCard), errors.Is(err, errUnknownMapping), errors.Is(err, errDenied):
		return err.Error()
	default:
		return "fixture_error"
	}
}

// Standard pipes are the private offline courier. No secrets in argv,
// process environment, diagnostics, or test output. A child serves one round.
func TestEndpoint(t *testing.T) {
	if os.Getenv("OCTACT_ICE_CHILD") != "1" {
		t.SkipNow()
	}
	in := json.NewDecoder(io.LimitReader(os.Stdin, 8192))
	out := json.NewEncoder(os.Stdout)
	var init bootstrap
	if in.Decode(&init) != nil {
		t.Fatal("init")
	}
	if !fixtureIP(init.IP) {
		t.Fatal("invalid family")
	}
	c, err := net.ListenUDP(family(init.IP), udp(netip.AddrPortFrom(init.IP, 0)))
	if err != nil {
		t.Fatal("bind")
	}
	defer c.Close()
	if out.Encode(event{Stage: "bound", Bound: endpoint(c.LocalAddr())}) != nil {
		t.Fatal("bound")
	}
	var req setup
	if in.Decode(&req) != nil {
		t.Fatal("approval")
	}
	journal := audit.NewJournal(init.Dir)
	record := func(action string, at time.Time, err error) {
		code := ""
		if err != nil {
			code, _, _ = strings.Cut(outcome(err), " ")
		}
		journal.Record(audit.DirectionOutbound, "cli", req.Plan.Peer, action, time.Since(at), code)
	}
	at := time.Now()
	store, err := config.Open(host{}, init.Dir)
	if err != nil {
		t.Fatal("open identity")
	}
	self := store.Settings().NodeID
	if store.Close() != nil || self != req.Plan.Self {
		t.Fatal("wrong instance")
	}
	ctx, stop := context.WithDeadline(t.Context(), time.Unix(req.Plan.Until, 0))
	defer stop()
	unblock := context.AfterFunc(ctx, func() { os.Stdin.Close() })
	defer unblock()
	var r *round
	if req.Observe != nil {
		s := &socket{PacketConn: c, bound: endpoint(c.LocalAddr()), policy: req.Plan}
		var ports [2]addr
		candidate, proof, observeErr := s.observe(ctx, *req.Observe)
		err = observeErr
		if err == nil {
			if out.Encode(event{Stage: "observed"}) != nil || in.Decode(&ports) != nil {
				t.Fatal("port approval")
			}
			r, err = prepareObserved(ctx, s, *req.Observe, ports, candidate, proof)
		}
		record("ice_observe", at, err)
		if err != nil {
			if s.Close() != nil {
				t.Error("close binding")
			}
			out.Encode(event{Stage: outcome(err), Stats: s.stats()})
			return
		}
		at = time.Now()
	} else {
		r, err = prepare(ctx, c, req.Plan)
	}
	if err != nil {
		record("ice_exchange", at, err)
		out.Encode(event{Stage: outcome(err)})
		return
	}
	s := r.s
	defer func() {
		if r.Close() != nil {
			t.Error("close")
		}
		out.Encode(event{Stage: "closed", Stats: s.stats()})
	}()
	if req.Observe != nil {
		if len(req.Offer) != 0 || out.Encode(event{Stage: "gathered"}) != nil || in.Decode(&req.Offer) != nil {
			t.Fatal("offline handoff")
		}
		at = time.Now()
	}
	raw, err := r.exchange(req.Offer)
	record("ice_exchange", at, err)
	if err != nil {
		out.Encode(event{Stage: outcome(err)})
		return
	}
	if out.Encode(event{Stage: "card", Card: raw}) != nil {
		t.Fatal("card")
	}
	var cmd start
	if in.Decode(&cmd) != nil {
		t.Fatal("start")
	}
	check, cancel := context.WithTimeout(ctx, min(cmd.Budget, 5*time.Second))
	defer cancel()
	if cmd.Cancel {
		s.onCheck = cancel
	}
	if cmd.Abort {
		cancel()
	}
	at = time.Now()
	pc, err := r.connect(check, cmd.Answer)
	record("ice_check", at, err)
	if err != nil {
		out.Encode(event{Stage: outcome(err)})
		return
	}
	p := s.policy
	h := host{}
	renamed, release := make(chan struct{}), make(chan struct{})
	if cmd.DelayReceipt {
		// Pairings serializes writes. Pause after redemption (the second
		// replacement, following issue) becomes visible, before replying.
		writes := 0
		h.afterPairing = func() {
			writes++
			if writes == 2 {
				close(renamed)
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
		}
	}
	e := node.New(h, init.Dir, "ice-lab")
	if cmd.WrongSelf {
		p.Self = digest(raw)
	}
	err = e.StartInviteICELab(ctx, pc, p.Local.String(), p.Remote.String(), p.Self, p.Peer)
	if cmd.WrongSelf && err == protocol.ErrAuth {
		// Keep ICE alive until both sides have checked their identities.
		var stop bool
		if out.Encode(event{Stage: errDenied.Error()}) != nil || in.Decode(&stop) != nil || !stop {
			t.Fatal("identity barrier")
		}
		return
	}
	if err != nil {
		t.Fatal("P2 start")
	}
	if out.Encode(event{Stage: "ready"}) != nil {
		t.Fatal("ready")
	}
	if cmd.DelayReceipt {
		select {
		case <-renamed:
		case <-ctx.Done():
			t.Fatal("no redemption")
		}
		var resume bool
		if out.Encode(event{Stage: "renamed"}) != nil || in.Decode(&resume) != nil || !resume {
			t.Fatal("receipt barrier")
		}
		close(release)
	}
	var shutdown bool
	if in.Decode(&shutdown) != nil || !shutdown {
		t.Error("stop")
	}
	done, finish := context.WithTimeout(context.Background(), 3*time.Second)
	defer finish()
	if e.Stop(done) != nil {
		t.Error("P2 stop")
	}
	if _, err := pc.WriteTo([]byte{1}, udp(p.Remote)); !errors.Is(err, net.ErrClosed) {
		t.Error("retired path")
	}
}

func (s *socket) stats() result {
	return result{
		Sent: s.sent.Load(), Checks: s.checks.Load(), Data: s.data.Load(), Filtered: s.filtered.Load(),
		Rejected: s.rejected.Load(), Overlap: s.overlaps.Load(), Bound: s.boundOnce.Load(),
		Closed: s.closed.Load(), Probes: s.probes.Load(),
	}
}

type bootstrap struct {
	Dir string
	IP  netip.Addr
}

func family(ip netip.Addr) string {
	if ip.Is6() {
		return "udp6"
	}
	return "udp4"
}

type instance struct{ dir, id, token string }

func fresh(t *testing.T) instance {
	dir := t.TempDir()
	s, err := config.Open(host{}, dir)
	if err != nil {
		t.Fatal("config")
	}
	if s.Update(func(v *config.Settings) { v.Name = "合成节点 🐙 + 50%" }) != nil {
		t.Fatal("label")
	}
	v := s.Settings()
	if s.Close() != nil {
		t.Fatal("store")
	}
	return instance{dir, v.NodeID, v.Token}
}

type child struct {
	instance
	cmd         *exec.Cmd
	in          *json.Encoder
	out         *json.Decoder
	diagnostics bytes.Buffer
	bound       addr
	rt          localapi.Runtime
}

func spawn(t *testing.T, v instance, ip netip.Addr) *child {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestEndpoint$")
	cmd.Env = append(os.Environ(), "OCTACT_ICE_CHILD=1", "QUIC_GO_DISABLE_RECEIVE_BUFFER_WARNING=true")
	w, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal("stdin")
	}
	rd, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal("stdout")
	}
	c := &child{instance: v, cmd: cmd, in: json.NewEncoder(w), out: json.NewDecoder(rd)}
	cmd.Stderr = &c.diagnostics
	if cmd.Start() != nil {
		t.Fatal("start child")
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
	})
	c.send(t, bootstrap{v.dir, ip})
	c.bound = c.read(t, "bound").Bound
	if c.bound.Addr() != ip || c.bound.Port() == 0 {
		t.Fatal("invalid bind")
	}
	return c
}

func (c *child) send(t *testing.T, v any) {
	t.Helper()
	if c.in.Encode(v) != nil {
		t.Fatal("private pipe write")
	}
}

func (c *child) read(t *testing.T, want string) event {
	t.Helper()
	var e event
	if c.out.Decode(&e) != nil {
		t.Fatalf("missing child stage %s", want)
	}
	if e.Stage != want {
		t.Fatalf("unexpected child stage, expected %q", want)
	}
	return e
}

func (c *child) finish(t *testing.T, prepared bool) result {
	t.Helper()
	var s result
	if prepared {
		s = c.read(t, "closed").Stats
		if !s.Bound || !s.Closed || s.Overlap != 0 || s.Rejected != 0 {
			t.Fatal("socket ownership or destination")
		}
	}
	if c.cmd.Wait() != nil || c.diagnostics.Len() != 0 {
		t.Fatal("child failure or unexpected diagnostic")
	}
	if _, err := os.Stat(filepath.Join(c.dir, "runtime.json")); !os.IsNotExist(err) {
		t.Fatal("runtime record still present")
	}
	probe, err := net.ListenUDP(family(c.bound.Addr()), udp(c.bound))
	if err != nil {
		t.Fatal("port still held")
	}
	probe.Close()
	return s
}
