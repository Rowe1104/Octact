// Cross-provider contract tests. No native APIs, network imports or process
// creation are required. synctest makes every timer and goroutine observable.
package providers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/internal/latch"
	"octact/core/internal/policy"
	"octact/core/internal/protocol"
	"octact/core/internal/providers/procprov"
	"octact/core/internal/providers/ptyprov"
	"octact/core/ports"
)

type object = protocol.Object
type storage struct{}

func (storage) Lock(name string) (io.Closer, error) { return os.Create(name) }

func (storage) Replace(a, b string) error { return os.Rename(a, b) }

type fixture struct {
	t                  *testing.T
	store              policy.Store
	stop               *latch.Latch
	ctx                context.Context
	cancel             context.CancelFunc
	s, other           *policy.Session
	data               []byte
	id                 int
	alarms             chan string
	ownerDone, revoked chan struct{}
}

func setup(t *testing.T) *fixture {
	data, err := os.ReadFile("../../../examples/policy.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	raw := strings.NewReplacer(
		"enabled: false", "enabled: true",
		"local_scopes: [readonly]", "local_scopes: [readonly, exec, tunnel]",
		"inbound_max_scopes: [readonly]", "inbound_max_scopes: [readonly, exec, tunnel]",
		"outbound_targets: []", "outbound_targets: [bench]",
		"allowed_programs: []", "allowed_programs: ['/bin/test', '/bin/sh']",
		"allow_pty: false", "allow_pty: true",
		"allowed_destinations: []", "allowed_destinations: ['127.0.0.1:9000','127.0.0.1:8000','127.0.0.1:7680','[fd00:ec2::254]:80','[::ffff:127.0.0.1]:7680']",
	).Replace(string(data))
	f := &fixture{t: t, data: []byte(raw), alarms: make(chan string, 8)}
	if err = f.store.Apply(f.data); err != nil {
		t.Fatal(err)
	}
	f.stop, err = latch.Open(storage{}, filepath.Join(t.TempDir(), "state"), latch.Hooks{Cancel: func() {}, ClearQueues: func() {}, AuditPause: func(uint64) {}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.stop.Close(); err != nil {
			t.Error(err)
		}
	})
	if err = f.stop.Resume(f.stop.Generation(), latch.Checks{NoResiduals: true, NoQuarantinedRoots: true, PolicyValid: true, AuditWritable: true, LocalAdminConfirmed: true, IndependentStopReady: true}); err != nil {
		t.Fatal(err)
	}
	f.ctx, f.cancel = context.WithCancel(t.Context())
	t.Cleanup(f.cancel)
	f.s = f.bind(f.ctx, "alice", policy.Local)
	f.other = f.bind(t.Context(), "bob", policy.Local)
	return f
}

func (f *fixture) bind(ctx context.Context, who string, dir policy.Direction) *policy.Session {
	a := policy.Authority{Direction: dir, Generation: f.store.Inspect().Generation}
	scopes := []string{"readonly", "exec", "tunnel"}
	if who == "guest" {
		scopes = scopes[:1]
	}
	if dir == policy.Inbound {
		a.InboundGrant = scopes
	} else {
		a.LocalACL = scopes
	}
	if dir == policy.Outbound {
		a.BoundAlias = "bench"
	}
	// The real runtime owns durable deduplication. This fake ticket source
	// only tests single consumption and provider denial of missing tickets.
	var claimed sync.Map
	consume := func(_ context.Context, raw []byte) error {
		op, err := protocol.ParseOperation(raw)
		if err != nil {
			return err
		}
		if _, loaded := claimed.LoadOrStore(op.RequestID, true); loaded {
			return protocol.Code("ERR_REQUEST_CONFLICT")
		}
		return nil
	}
	owner, revoked := make(chan struct{}), make(chan struct{})
	if f.s == nil {
		f.ownerDone, f.revoked = owner, revoked
	}
	s, err := f.store.Bind(ctx, f.stop, policy.Binding{OwnerDone: owner, Revoked: revoked, Consume: consume, Subject: who, Target: "bench", Control: "one", Grant: 1, Ticket: f.stop.Generation(), Authority: a})
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *fixture) alarm(id string) { f.alarms <- id }

type runner interface {
	Run(context.Context, *policy.Session, []byte) (object, error)
}

func (f *fixture) request(method string, p object) []byte {
	f.id++
	params := object{"payload": p, "timeout_ms": 1000}
	if method != "process.list" && method != "pty.read" && method != "tunnel.list" {
		params["request_id"] = fmt.Sprintf("0194b1e8-8f2a-7d3c-9c12-%012x", f.id)
	}
	raw, _ := json.Marshal(object{"jsonrpc": "2.0", "method": method, "id": fmt.Sprint(f.id), "params": params})
	return raw
}

func (f *fixture) call(p runner, s *policy.Session, method string, payload object, want error) object {
	f.t.Helper()
	raw := f.request(method, payload)
	result, err := p.Run(f.t.Context(), s, raw)
	if err != want {
		f.t.Fatalf("%s got %v want %v", method, err, want)
	}
	if want == nil {
		call, err := protocol.Bind(raw)
		if err != nil {
			f.t.Fatal(err)
		}
		if _, err = call.EncodeResponse(object{"id": fmt.Sprint(f.id), "jsonrpc": "2.0", "result": result}); err != nil {
			f.t.Fatal(method, "invalid result", err)
		}
	}
	return result
}

type host struct {
	last *child
	live atomic.Int32
	fail bool
}
type child struct {
	born   ports.Birth
	done   chan struct{}
	host   *host
	input  *io.PipeReader
	output *io.PipeWriter
	size   ports.Size
}

func (c *child) Birth() ports.Birth { return c.born }

func (c *child) Done() <-chan struct{} { return c.done }

func (c *child) Stop(b ports.Birth) error {
	if c.born != b || c.host.fail {
		return os.ErrInvalid
	}
	c.host.live.Add(-1)
	close(c.done)
	return nil
}

func (c *child) Read(b []byte) (int, error) { return c.input.Read(b) }

func (c *child) Write(b []byte) (int, error) { return c.output.Write(b) }

func (c *child) Resize(s ports.Size) error { c.size = s; return nil }

func (c *child) Close() error { c.output.Close(); return c.input.Close() }

func (h *host) Start(cmd ports.ManagedCommand) (ports.Process, error) {
	if err := cmd.Check(); err != nil {
		return nil, err
	}
	if cmd.Dir != "/work" || cmd.Argv[0] != "/bin/test" {
		return nil, ports.ErrProgram
	}
	h.live.Add(1)
	h.last = &child{born: ports.Birth{PID: int(h.live.Load()) + 10, Started: 42}, done: make(chan struct{}), host: h}
	return h.last, nil
}

func (h *host) OpenTerminal(cmd ports.ManagedCommand, size ports.Size) (ports.Terminal, error) {
	_, err := h.Start(cmd)
	if err != nil {
		return nil, err
	}
	h.last.input, h.last.output = io.Pipe()
	h.last.size = size
	return h.last, nil
}

func launch() object { return object{"argv": []string{"/bin/test", "secret-argument"}} }

func terminal() object { return object{"argv": []string{"/bin/test"}, "rows": 25, "cols": 80} }

func TestProcessPolicyQuotaOwnership(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		h := &host{}
		p := procprov.New(h, "/work", f.alarm)
		for _, args := range [][]string{{"test"}, {"/other"}, {"/bin/test", "rm", "-rf", "/"}, {"/bin/sh"}} {
			f.call(p, f.s, "process.launch", object{"argv": args}, policy.ErrCommand)
		}
		denied := launch()
		denied["interactive"] = true
		f.call(p, f.s, "process.launch", denied, protocol.ErrParams)
		denied = launch()
		denied["cwd"] = "/elsewhere"
		f.call(p, f.s, "process.launch", denied, protocol.Code("ERR_POLICY_PATH_DENIED"))
		f.call(p, f.bind(t.Context(), "guest", policy.Local), "process.launch", launch(), policy.ErrScope)
		var id string
		for range 8 {
			id = f.call(p, f.s, "process.launch", launch(), nil)["process_id"].(string)
		}
		same := f.bind(t.Context(), "alice", policy.Local)
		f.call(p, same, "process.launch", launch(), protocol.ErrLimit)
		if h.live.Load() != 8 {
			t.Fatal(h.live.Load())
		}
		items := f.call(p, f.s, "process.list", object{}, nil)["items"].([]object)
		if len(items) != 8 || strings.Contains(fmt.Sprint(items), "secret") {
			t.Fatal("unsafe listing")
		}
		if len(f.call(p, f.other, "process.list", object{}, nil)["items"].([]object)) != 0 {
			t.Fatal("foreign listing")
		}
		kill := object{"process_id": id}
		f.call(p, f.other, "process.kill", kill, policy.ErrScope)
		f.call(p, same, "process.kill", kill, policy.ErrScope)
		f.call(p, f.s, "process.kill", object{"pid": 18}, protocol.ErrParams)
		f.call(p, f.s, "process.kill", kill, nil)
		f.call(p, f.s, "process.kill", kill, policy.ErrUnavailable)
		time.Sleep(time.Hour)
		synctest.Wait()
		if h.live.Load() != 0 {
			t.Fatal("unreaped")
		}
		h.fail = true
		id = f.call(p, f.s, "process.launch", launch(), nil)["process_id"].(string)
		f.call(p, f.s, "process.kill", object{"process_id": id}, protocol.Code("ERR_IO"))
		if <-f.alarms != id {
			t.Fatal("missing residual")
		}
	})
}

func TestPTYOffsetsEncodingAndIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		h := &host{}
		p := ptyprov.New(h, "/work", f.alarm)
		id := f.call(p, f.s, "pty.open", terminal(), nil)["pty_id"]
		read := func(offset, maxBytes int, want error) object {
			return f.call(p, f.s, "pty.read", object{"pty_id": id, "offset": offset, "max_bytes": maxBytes}, want)
		}
		read(0, 3, protocol.Code("ERR_TIMEOUT"))
		resize := object{"pty_id": id, "rows": 40, "cols": 100}
		f.call(p, f.other, "pty.resize", resize, policy.ErrScope)
		f.call(p, f.s, "pty.resize", resize, nil)
		if h.last.size.Rows != 40 {
			t.Fatal("not resized")
		}
		text := "中😀文"
		f.call(p, f.s, "pty.write", object{"pty_id": id, "text": text}, nil)
		read(0, 2, protocol.ErrLimit)
		read(1, 3, protocol.ErrLimit)
		for range 2 {
			got := read(0, 5, nil)
			if got["text"] != "中" || got["next_offset"] != 3 {
				t.Fatal(got)
			}
		}
		if read(3, 7, nil)["text"] != "😀文" {
			t.Fatal("multibyte")
		}
		if _, err := h.last.output.Write([]byte(strings.Repeat("a", 1<<20))); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		read(0, 4, protocol.ErrLimit)
		if read(len(text), 4, nil)["text"] != "aaaa" {
			t.Fatal("ring")
		}
		h.last.output.Close()
		if read(len(text)+(1<<20), 8, nil)["eof"] != true {
			t.Fatal("missing EOF")
		}
		f.call(p, f.s, "pty.close", object{"pty_id": id}, nil)
		read(0, 5, policy.ErrUnavailable)
		for _, bad := range []string{"\xff", "\xe4\xb8", "\ufffd"} {
			id = f.call(p, f.s, "pty.open", terminal(), nil)["pty_id"]
			h.last.output.Write([]byte(bad))
			h.last.output.Close()
			read(0, 4, protocol.ErrEncoding)
		}
		id = f.call(p, f.s, "pty.open", terminal(), nil)["pty_id"]
		f.call(p, f.s, "pty.open", terminal(), protocol.ErrLimit)
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if h.live.Load() != 0 {
			t.Fatal(h.live.Load())
		}
		read(0, 4, policy.ErrUnavailable)
		id = f.call(p, f.s, "pty.open", terminal(), nil)["pty_id"]
		resize["pty_id"] = id
		for range 14 {
			time.Sleep(4 * time.Minute)
			f.call(p, f.s, "pty.resize", resize, nil)
		}
		time.Sleep(4 * time.Minute)
		synctest.Wait()
		read(0, 4, policy.ErrUnavailable)
		if h.live.Load() != 0 {
			t.Fatal("absolute deadline")
		}
	})
}

func TestPTYPolicyAndSplitInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		h := &host{}
		p := ptyprov.New(h, "/work", f.alarm)
		f.call(p, f.bind(t.Context(), "guest", policy.Local), "pty.open", terminal(), policy.ErrScope)
		req := terminal()
		req["argv"] = []string{"/bin/test", "rm", "-rf", "/"}
		f.call(p, f.s, "pty.open", req, policy.ErrCommand)
		id := f.call(p, f.s, "pty.open", terminal(), nil)["pty_id"]
		read := object{"pty_id": id, "offset": 0, "max_bytes": 4}
		ctx, cancel := context.WithCancel(t.Context())
		result := make(chan error, 1)
		raw := f.request("pty.read", read)
		go func() { _, err := p.Run(ctx, f.s, raw); result <- err }()
		synctest.Wait()
		cancel()
		if err := <-result; err != protocol.Code("ERR_CANCELLED") {
			t.Fatal(err)
		}
		for _, b := range []byte("😀") {
			if _, err := h.last.output.Write([]byte{b}); err != nil {
				t.Fatal(err)
			}
		}
		if r := f.call(p, f.s, "pty.read", read, nil); r["text"] != "😀" {
			t.Fatal(r)
		}
		if err := f.store.Apply([]byte(strings.ReplaceAll(string(f.data), "allow_pty: true", "allow_pty: false"))); err != nil {
			t.Fatal(err)
		}
		f.call(p, f.bind(t.Context(), "alice", policy.Local), "pty.open", terminal(), policy.ErrCommand)
		synctest.Wait()
		if h.live.Load() != 0 {
			t.Fatal("policy reload")
		}
	})
}

func TestWriteAdmissionSingleUse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		h := &host{}
		p := procprov.New(h, "/work", f.alarm)
		a := policy.Authority{Direction: policy.Local, Generation: 1, LocalACL: []string{"readonly", "exec"}}
		unreserved, err := f.store.Bind(f.ctx, f.stop, policy.Binding{Subject: "guest", Control: "one", Target: "local", Grant: 1, Ticket: f.stop.Generation(), Authority: a, OwnerDone: f.ownerDone, Revoked: f.revoked})
		if err != nil {
			t.Fatal(err)
		}
		f.call(p, unreserved, "process.launch", launch(), policy.ErrUnavailable)
		raw := f.request("process.launch", launch())
		results := make(chan error, 16)
		for range 16 {
			go func() { _, err := p.Run(t.Context(), f.s, raw); results <- err }()
		}
		var success int
		for range 16 {
			err := <-results
			if err == nil {
				success++
			} else if err != protocol.Code("ERR_REQUEST_CONFLICT") {
				t.Fatal(err)
			}
		}
		if success != 1 || h.live.Load() != 1 {
			t.Fatal("duplicate dispatch")
		}
		f.cancel()
		synctest.Wait()
		if h.live.Load() != 0 {
			t.Fatal("left running")
		}
	})
}
