package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/ports"
)

type fakeManagedProc struct {
	pid    int
	done   chan struct{}
	killed atomic.Bool
	out    []byte
	once   sync.Once
}

func (p *fakeManagedProc) PID() int              { return p.pid }
func (p *fakeManagedProc) Running() bool         { return !p.killed.Load() }
func (p *fakeManagedProc) ExitCode() (int, bool) { return 0, p.killed.Load() }
func (p *fakeManagedProc) Output() []byte        { return p.out }
func (p *fakeManagedProc) Done() <-chan struct{} { return p.done }
func (p *fakeManagedProc) Kill(_ bool) error {
	p.once.Do(func() {
		p.killed.Store(true)
		close(p.done)
	})
	return nil
}

type fakePTY struct {
	pid  int
	pr   *io.PipeReader
	pw   *io.PipeWriter
	done chan struct{}
	once sync.Once
}

func newFakePTY(pid int) *fakePTY {
	pr, pw := io.Pipe()
	return &fakePTY{pid: pid, pr: pr, pw: pw, done: make(chan struct{})}
}

func (p *fakePTY) PID() int                    { return p.pid }
func (p *fakePTY) Read(b []byte) (int, error)  { return p.pr.Read(b) }
func (p *fakePTY) Write(b []byte) (int, error) { return p.pw.Write(b) }
func (p *fakePTY) Resize(ports.PTYSize) error  { return nil }
func (p *fakePTY) Done() <-chan struct{}       { return p.done }
func (p *fakePTY) Close() error {
	p.once.Do(func() {
		_ = p.pw.Close()
		_ = p.pr.Close()
		close(p.done)
	})
	return nil
}

type fixture struct{}

func (fixture) Target() (string, string) { return "linux", "amd64" }
func (fixture) Secure(dir string) error  { return os.MkdirAll(dir, 0700) }
func (fixture) CheckFile(string) error   { return nil }
func (fixture) Lock(path string) (io.Closer, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
}
func (fixture) Replace(temp, target string) error { return os.Rename(temp, target) }
func (fixture) Desktop() string                   { return "headless" }
func (fixture) Overview(string) (uint64, uint64, uint64, uint64, error) {
	return 1024, 512, 4096, 2048, nil
}
func (fixture) Exec(_ context.Context, req ports.ExecRequest) (ports.ExecResult, error) {
	if req.Command == "fail" {
		return ports.ExecResult{ExitCode: 2, Stderr: []byte("boom")}, nil
	}
	msg := req.Command
	if msg == "" {
		msg = strings.Join(req.Argv, " ")
	}
	return ports.ExecResult{ExitCode: 0, Stdout: []byte("ok:" + msg)}, nil
}
func (fixture) StartProcess(req ports.ProcessRequest) (ports.ManagedProcess, error) {
	return &fakeManagedProc{pid: 4242, done: make(chan struct{}), out: []byte("started:" + req.Command)}, nil
}
func (fixture) ListOSProcesses(filter string) ([]ports.OSProcess, error) {
	return []ports.OSProcess{{PID: 100, Name: "init"}}, nil
}
func (fixture) KillOSProcess(int, bool) error { return nil }
func (fixture) OpenPTY(ports.PTYRequest) (ports.PTYSession, error) {
	return newFakePTY(5252), nil
}

func launch(t *testing.T) (*Engine, localapi.Runtime, context.CancelFunc) {
	t.Helper()
	return launchWithHost(t, fixture{})
}

func launchWithHost(t *testing.T, fs Native) (*Engine, localapi.Runtime, context.CancelFunc) {
	t.Helper()
	d := t.TempDir()
	store, err := config.Open(fs, d)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Update(func(c *config.Settings) {
		c.ListenAddr = "127.0.0.1:0"
		c.EasyTierEnabled = false
	}); err != nil {
		t.Fatal(err)
	}
	store.Close()
	e := New(fs, d, "test")
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	if err = e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		deadline, done := context.WithTimeout(context.Background(), 2*time.Second)
		defer done()
		if err := e.Stop(deadline); err != nil {
			t.Error(err)
		}
	})
	client, err := localapi.Client(fs, d)
	if err != nil {
		t.Fatal(err)
	}
	return e, client, cancel
}

func callJSON(t *testing.T, rt localapi.Runtime, action string, args map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	res, err := rt.Call(t.Context(), "cli", action, raw)
	if err != nil {
		t.Fatalf("%s failed: %v", action, err)
	}
	var out map[string]any
	if err := json.Unmarshal(res, &out); err != nil {
		t.Fatalf("%s decode: %v (%s)", action, err, string(res))
	}
	return out
}

// A pooled HTTP client can finish a dial after another connection has
// already served the request. Such a socket has no request to drain.
func TestShutdownWithUnusedLocalConnection(t *testing.T) {
	e, rt, _ := launch(t)
	spare, err := net.DialTimeout("tcp4", rt.Addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer spare.Close()

	// The next connection must be accepted after the spare, without sleeps.
	callJSON(t, rt, "settings", map[string]any{})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := e.Stop(ctx); err != nil {
		t.Fatalf("unused local connection prevented shutdown: %v", err)
	}
	if err := spare.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := spare.Read(b[:]); !errors.Is(err, io.EOF) {
		t.Fatalf("unused socket not closed cleanly: %v", err)
	}
}

func TestMultiNodeEndToEndAndSecurity(t *testing.T) {
	ctrl, ctrlAPI, _ := launch(t)
	nodeA, apiA, _ := launch(t)
	nodeB, apiB, cancelB := launch(t)

	// Reject wrong local API token.
	bad := ctrlAPI
	bad.Token = config.Secret()
	if _, err := bad.Call(t.Context(), "cli", "settings", json.RawMessage("{}")); err == nil {
		t.Fatal("wrong runtime token accepted")
	}

	// Reject wrong certificate fingerprint pin.
	codeA := callJSON(t, apiA, "connection_code", map[string]any{})["code"].(string)
	codeB := callJSON(t, apiB, "connection_code", map[string]any{})["code"].(string)
	parsedA, err := config.Parse(codeA)
	if err != nil {
		t.Fatal(err)
	}
	fake := parsedA
	fake.NodeID = config.NodeID([]byte("wrong-pin"))
	if _, _, err := ctrl.remoteStatus(t.Context(), fake); !errors.Is(err, errAuth) {
		t.Fatalf("expected ERR_AUTH for wrong pin, got %v", err)
	}

	// Add both hosts via connection codes.
	callJSON(t, ctrlAPI, "hosts_add", map[string]any{"code": codeA, "alias": "alpha"})
	callJSON(t, ctrlAPI, "hosts_add", map[string]any{"code": codeB, "alias": "beta"})

	// hosts_list with ping=true.
	listRaw, err := ctrlAPI.Call(t.Context(), "cli", "hosts_list", json.RawMessage(`{"ping":true}`))
	if err != nil {
		t.Fatal(err)
	}
	var entries []Entry
	if err := json.Unmarshal(listRaw, &entries); err != nil || len(entries) != 3 {
		t.Fatalf("hosts_list unexpected: %s (%v)", listRaw, err)
	}
	for _, entry := range entries {
		if !entry.Online {
			t.Fatalf("host %s not online: %+v", entry.Alias, entry)
		}
	}

	// Concurrent exec on both remote hosts.
	var wg sync.WaitGroup
	for _, host := range []string{"alpha", "beta"} {
		wg.Go(func() {
			out := callJSON(t, ctrlAPI, "exec", map[string]any{"host": host, "command": "hello-" + host})
			if out["stdout"] != "ok:hello-"+host {
				t.Errorf("exec %s got %v", host, out)
			}
		})
	}
	wg.Wait()

	// FS write, list, read, log_tail, and streaming remote A -> remote B transfer.
	workDir := t.TempDir()
	fileA := filepath.Join(workDir, "a", "data.txt")
	fileB := filepath.Join(workDir, "b", "copied.txt")
	content := "line1 中文测试\nline2 needle match\nline3 end\n"
	callJSON(t, ctrlAPI, "fs_write", map[string]any{"host": "alpha", "path": fileA, "content": content, "mkdir": true})

	readRes := callJSON(t, ctrlAPI, "fs_read", map[string]any{"host": "alpha", "path": fileA, "start_line": 2, "end_line": 2})
	if readRes["content"] != "line2 needle match" {
		t.Fatalf("fs_read line range mismatch: %v", readRes)
	}

	tailRes := callJSON(t, ctrlAPI, "log_tail", map[string]any{"host": "alpha", "path": fileA, "lines": 5, "pattern": "needle"})
	lines := tailRes["lines"].([]any)
	if len(lines) != 1 || lines[0] != "line2 needle match" {
		t.Fatalf("log_tail mismatch: %v", tailRes)
	}

	// Remote A -> Remote B streaming transfer!
	xRes := callJSON(t, ctrlAPI, "fs_transfer", map[string]any{
		"from_host": "alpha", "from_path": fileA,
		"to_host": "beta", "to_path": fileB,
	})
	if int(xRes["files"].(float64)) != 1 {
		t.Fatalf("transfer stats: %v", xRes)
	}
	gotBytes, err := os.ReadFile(fileB)
	if err != nil || string(gotBytes) != content {
		t.Fatalf("transferred content mismatch: %q (%v)", string(gotBytes), err)
	}

	// Process start / list / kill on remote host.
	procStart := callJSON(t, ctrlAPI, "process_start", map[string]any{"host": "alpha", "command": "worker"})
	procID := procStart["process_id"].(string)
	procList := callJSON(t, ctrlAPI, "process_list", map[string]any{"host": "alpha"})
	if len(procList["managed"].([]any)) != 1 {
		t.Fatalf("process_list: %v", procList)
	}
	callJSON(t, ctrlAPI, "process_kill", map[string]any{"host": "alpha", "pid_or_id": procID, "force": true})

	// PTY open / io / close on remote host.
	ptyOpen := callJSON(t, ctrlAPI, "pty_open", map[string]any{"host": "alpha", "rows": 30, "cols": 100})
	ptyID := ptyOpen["pty_id"].(string)
	ptyIO := callJSON(t, ctrlAPI, "pty_io", map[string]any{"host": "alpha", "pty_id": ptyID, "input": "ping-pty\n", "wait_ms": 500})
	if !strings.Contains(ptyIO["output"].(string), "ping-pty") {
		t.Fatalf("pty_io output mismatch: %v", ptyIO)
	}
	callJSON(t, ctrlAPI, "pty_close", map[string]any{"host": "alpha", "pty_id": ptyID})

	// Tunnel open / real TCP echo over forwarded port / list / close.
	echoLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	tunRes := callJSON(t, ctrlAPI, "tunnel_open", map[string]any{"host": "alpha", "remote_addr": echoLn.Addr().String()})
	tunID := tunRes["tunnel_id"].(string)
	localAddr := tunRes["local_addr"].(string)
	tc, err := net.DialTimeout("tcp", localAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial tunnel: %v", err)
	}
	payload := []byte("octact-tunnel-echo-中文")
	if _, err := tc.Write(payload); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, len(payload))
	if _, err := io.ReadFull(tc, reply); err != nil || !bytes.Equal(reply, payload) {
		t.Fatalf("tunnel echo mismatch: %q (%v)", reply, err)
	}
	tc.Close()
	tunList := callJSON(t, ctrlAPI, "tunnel_list", map[string]any{})
	if len(tunList["tunnels"].([]any)) != 1 {
		t.Fatalf("tunnel_list: %v", tunList)
	}
	callJSON(t, ctrlAPI, "tunnel_close", map[string]any{"tunnel_id": tunID})

	// Headless GUI must return ERR_HEADLESS_DISPLAY.
	if _, err := ctrlAPI.Call(t.Context(), "cli", "gui_windows", json.RawMessage(`{"host":"alpha"}`)); err == nil || err.Error() != "ERR_HEADLESS_DISPLAY" {
		t.Fatalf("expected ERR_HEADLESS_DISPLAY, got %v", err)
	}

	// Reset token on alpha: alpha rejects old creds, beta remains unaffected!
	tokenA := nodeA.store.Settings().Token
	callJSON(t, apiA, "reset_token", map[string]any{})
	if _, err := ctrlAPI.Call(t.Context(), "cli", "host_status", json.RawMessage(`{"host":"alpha"}`)); err == nil || err.Error() != "ERR_AUTH" {
		t.Fatalf("expected ERR_AUTH after reset_token, got %v", err)
	}
	callJSON(t, ctrlAPI, "host_status", map[string]any{"host": "beta"})

	// Audit query & export must contain zero plaintext tokens, mesh secrets, or connection codes.
	exp := callJSON(t, ctrlAPI, "audit_export", map[string]any{"format": "jsonl"})
	auditText := exp["content"].(string)
	for _, secret := range []string{tokenA, nodeA.store.Settings().Token, nodeA.store.Settings().MeshSecret, "octact://connect"} {
		if strings.Contains(auditText, secret) {
			t.Fatalf("audit leaked secret %q", secret)
		}
	}

	// Clean shutdown of beta within 2 seconds, releasing runtime.json and ports.
	cancelB()
	select {
	case <-nodeB.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("stop timeout")
	}
	if _, err = os.Stat(filepath.Join(nodeB.dir, "runtime.json")); !os.IsNotExist(err) {
		t.Fatal("runtime.json remains after stop")
	}
	for _, addr := range []string{nodeB.addr, apiB.Addr} {
		c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err == nil {
			c.Close()
			t.Fatalf("port %s still open after stop", addr)
		}
	}
}

func TestManagedIDsDoNotCrossEngines(t *testing.T) {
	for _, tc := range []struct {
		open, close, key, arg, legacy string
		args                          map[string]any
	}{
		{"pty_open", "pty_close", "pty_id", "pty_id", "pty_1", map[string]any{"host": "local"}},
		{"process_start", "process_kill", "process_id", "pid_or_id", "proc_1", map[string]any{"host": "local", "command": "worker"}},
		{"tunnel_open", "tunnel_close", "tunnel_id", "tunnel_id", "tun_1", map[string]any{"host": "local", "remote_addr": "127.0.0.1:1"}},
	} {
		t.Run(tc.open, func(t *testing.T) {
			_, first, _ := launch(t)
			saved := callJSON(t, first, tc.open, tc.args)[tc.key].(string)
			closeArgs := func(id string) map[string]any { return map[string]any{tc.arg: id} }
			callJSON(t, first, tc.close, closeArgs(saved))
			_, second, _ := launch(t)
			fresh := callJSON(t, second, tc.open, tc.args)[tc.key].(string)
			for _, id := range []string{saved, tc.legacy} {
				raw, _ := json.Marshal(closeArgs(id))
				if _, err := second.Call(t.Context(), "mcp", tc.close, raw); err == nil || err.Error() != "ERR_NOT_FOUND" {
					t.Errorf("stale %q against %q: %v", id, fresh, err)
				}
			}
			callJSON(t, second, tc.close, closeArgs(fresh))
		})
	}
}
