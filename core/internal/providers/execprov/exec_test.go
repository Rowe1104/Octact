package execprov

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/internal/latch"
	"octact/core/internal/policy"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

type storage struct{}

func (storage) Lock(path string) (io.Closer, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
}
func (storage) Replace(src, dst string) error { return os.Rename(src, dst) }

func admission(t *testing.T, replace ...string) (*latch.Latch, policy.Lease) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "latch")
	if err := os.WriteFile(path, []byte("clean\n"), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := latch.Open(storage{}, path, latch.Hooks{Cancel: func() {}, ClearQueues: func() {}, AuditPause: func(uint64) {}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := l.Close(); err != nil {
			t.Error(err)
		}
	})
	b, err := os.ReadFile("../../../../examples/policy.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	store := new(policy.Store)
	if err = store.Apply([]byte(strings.NewReplacer(replace...).Replace(string(b)))); err != nil {
		t.Fatal(err)
	}
	return l, policy.Lease{Store: store, Authority: policy.Authority{Direction: policy.Local, Generation: 1, LocalACL: []string{"readonly", "exec"}}, Current: func() bool { return true }}
}

type executor func(context.Context, ports.Command) (int64, error)

func (f executor) Execute(ctx context.Context, c ports.Command) (int64, error) { return f(ctx, c) }

func fixture(t *testing.T, run executor, replace ...string) Provider {
	l, lease := admission(t, append(replace, "local_scopes: [readonly]", "local_scopes: [readonly, exec]", "allowed_programs: []", "allowed_programs: [/bin/a, /bin/sh]")...)
	return Provider{Latch: l, Generation: l.Generation(), Lease: lease, Executor: run, DefaultDir: "/private", Shells: map[string]string{"sh": "/bin/sh"}, Claim: func(context.Context, string, []byte, string) error { return nil }}
}

func request(payload string) []byte {
	return []byte(fmt.Sprintf(`{"jsonrpc":"2.0","method":"exec.run","id":"x","params":{"timeout_ms":30000,"request_id":"0194b1e8-8f2a-7d3c-9c12-4a2b3c4d5e6f","payload":%s}}`, payload))
}

const valid = `{"argv":["/bin/a","中文 😀","a b","\"","\\"]}`

func TestExecGate(t *testing.T) {
	calls := 0
	p := fixture(t, func(ctx context.Context, c ports.Command) (int64, error) {
		calls++
		if c.Dir != "/private" || c.BeforeStart() != nil || c.Argv[1] != "-c" || c.Argv[2] != "echo OK" {
			t.Fatal("shell")
		}
		return 0, nil
	})
	for _, payload := range []string{`{"argv":["a"]}`, `{"argv":["/bin/A"]}`, `{"argv":["/bin/a","rm","-rf","/"]}`, `{"shell":"sh","script":"echo OK"}`} {
		if _, err := p.Run(t.Context(), request(payload)); err != denied {
			t.Fatal(payload, err)
		}
	}
	p = fixture(t, p.Executor.Execute, "allow_shell: false", "allow_shell: true")
	if _, err := p.Run(t.Context(), request(`{"shell":"sh","script":"echo OK"}`)); err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{`{"shell":"sh","script":"FORMAT X:"}`, `{"shell":"pwsh","script":"echo OK"}`} {
		if _, err := p.Run(t.Context(), request(payload)); err != denied {
			t.Fatal(err)
		}
	}
	if _, err := p.Run(t.Context(), request(`{"argv":["/bin/a"],"cwd":"/private"}`)); err != protocol.Code("ERR_POLICY_PATH_DENIED") {
		t.Fatal(err)
	}
	p.Claim = func(context.Context, string, []byte, string) error { return protocol.Code("ERR_BUSY") }
	if _, err := p.Run(t.Context(), request(valid)); err != protocol.Code("ERR_BUSY") {
		t.Fatal(err)
	}
	p.Lease.Authority.LocalACL = []string{"readonly"}
	if _, err := p.Run(t.Context(), request(valid)); err != policy.ErrScope {
		t.Fatal(err)
	}
	p.Latch.Pause()
	if _, err := p.Run(t.Context(), request(valid)); err != latch.Paused || calls != 1 {
		t.Fatal(err, calls)
	}
}

func TestExecBudgetAndDrain(t *testing.T) {
	p := fixture(t, func(ctx context.Context, c ports.Command) (int64, error) {
		if strings.Join(c.Argv[1:], "|") != "中文 😀|a b|\"|\\" {
			t.Fatal("argv changed")
		}
		io.WriteString(c.Stderr, "错")
		for _, b := range []byte("首😀") {
			c.Stdout.Write([]byte{b})
		}
		n, err := io.Copy(c.Stdout, strings.NewReader(strings.Repeat("x", 2<<20)))
		if err != nil || n != 2<<20 {
			t.Fatal(n, err)
		}
		return 17, nil
	}, "max_output_bytes: 524288", "max_output_bytes: 9")
	r, err := p.Run(t.Context(), request(valid))
	if err != nil || r != (Result{17, "首", "错", true}) {
		t.Fatal(r, err)
	}
	p.Executor = executor(func(ctx context.Context, c ports.Command) (int64, error) {
		io.WriteString(c.Stdout, "123456789")
		c.Stderr.Write([]byte{0xff})
		return 0, nil
	})
	if _, err = p.Run(t.Context(), request(valid)); err != protocol.ErrEncoding {
		t.Fatal(err)
	}
	p = fixture(t, func(ctx context.Context, c ports.Command) (int64, error) {
		io.WriteString(c.Stdout, strings.Repeat("\x00", 500000))
		return 1, nil
	})
	r, err = p.Run(t.Context(), request(valid))
	b, _ := json.Marshal(r)
	if err != nil || !r.Truncated || len(b) > protocol.ResultBudget || len(r.Stdout) < 170000 {
		t.Fatal(len(b), err)
	}
}

func TestExecStopAndTimeout(t *testing.T) {
	for _, want := range []protocol.Code{latch.Paused, policy.ErrRevoked, "ERR_TIMEOUT", "ERR_CANCELLED"} {
		var p Provider
		var revoked atomic.Bool
		var cancel context.CancelFunc
		p = fixture(t, func(ctx context.Context, c ports.Command) (int64, error) {
			switch want {
			case latch.Paused:
				p.Latch.Pause()
			case policy.ErrRevoked:
				revoked.Store(true)
			case "ERR_CANCELLED":
				cancel()
			}
			<-ctx.Done()
			return 0, ctx.Err()
		}, "timeout_max_sec: 300", "timeout_max_sec: 1")
		if want == policy.ErrRevoked {
			p.Lease.Current = func() bool { return !revoked.Load() }
		}
		synctest.Test(t, func(t *testing.T) {
			ctx, stop := context.WithCancel(t.Context())
			cancel = stop
			defer stop()
			start := time.Now()
			_, err := p.Run(ctx, request(valid))
			if err != want {
				t.Fatal(err, want)
			}
			if want == "ERR_TIMEOUT" && time.Since(start) != time.Second {
				t.Fatal("wrong policy deadline")
			}
			if want != "ERR_TIMEOUT" && time.Since(start) > 40*time.Millisecond {
				t.Fatal("slow cancellation")
			}
		})
	}
}

func TestAdmissionCannotBeReused(t *testing.T) {
	var claims, runs int
	p := fixture(t, func(ctx context.Context, c ports.Command) (int64, error) {
		runs++
		return 0, nil
	})
	p.Claim = func(_ context.Context, id string, raw []byte, program string) error {
		if id != "0194b1e8-8f2a-7d3c-9c12-4a2b3c4d5e6f" || string(raw) != string(request(valid)) || program != "/bin/a" {
			t.Fatal("reservation mismatch")
		}
		claims++
		if claims > 1 {
			return protocol.Code("ERR_REQUEST_CONFLICT")
		}
		return nil
	}
	if _, err := p.Run(t.Context(), request(valid)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Run(t.Context(), request(valid)); err != protocol.Code("ERR_REQUEST_CONFLICT") {
		t.Fatal(err)
	}
	p.Claim = nil
	if _, err := p.Run(t.Context(), request(valid)); err != policy.ErrUnavailable {
		t.Fatal(err)
	}
	p.Claim = func(context.Context, string, []byte, string) error { return p.Latch.Pause() }
	if _, err := p.Run(t.Context(), request(valid)); err != latch.Paused || runs != 1 {
		t.Fatal(err, runs)
	}
}

func TestExecutionPolicyAndErrorMapping(t *testing.T) {
	p := fixture(t, func(ctx context.Context, c ports.Command) (int64, error) {
		deadline, _ := ctx.Deadline()
		if remaining := time.Until(deadline); remaining <= 0 || remaining > time.Second {
			t.Fatal(remaining)
		}
		return 0, fmt.Errorf("sensitive detail")
	}, "timeout_max_sec: 300", "timeout_max_sec: 1")
	if _, err := p.Run(t.Context(), request(valid)); err != protocol.Code("ERR_IO") {
		t.Fatal(err)
	}
	for _, tc := range []struct{ src, want error }{{ports.ErrProgram, denied}, {ports.ErrIsolation, policy.ErrUnavailable}} {
		p.Executor = executor(func(context.Context, ports.Command) (int64, error) { return 0, tc.src })
		if _, err := p.Run(t.Context(), request(valid)); err != tc.want {
			t.Fatal(err)
		}
	}
	p.Executor = executor(func(context.Context, ports.Command) (int64, error) { t.Fatal("unexpected dispatch"); return 0, nil })
	if _, err := p.Run(t.Context(), request("{\"argv\":[\"/bin/sh\",\"-c\",\"echo test\"]}")); err != denied {
		t.Fatal(err)
	}
	if _, err := p.Run(t.Context(), request("{\"argv\":[\"/bin/a\",\"\\u0000\"]}")); err != protocol.ErrParams {
		t.Fatal(err)
	}
	p.Lease.Authority.Generation++
	if _, err := p.Run(t.Context(), request(valid)); err != policy.ErrRevoked {
		t.Fatal(err)
	}
}
