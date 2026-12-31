//go:build arm64 && !ios

package node

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

// Keep the real v2 handler and its timeout, audit and encoding. No subprocess
// is ever launched for a peer command.
type execTestHost struct {
	fixture
	label              string
	started, cancelled chan struct{}
}

func (h execTestHost) Exec(ctx context.Context, req ports.ExecRequest) (ports.ExecResult, error) {
	if req.MaxOut != maxExecOutputBytes {
		return ports.ExecResult{}, protocol.ErrLimit
	}
	switch req.Command {
	case "hold":
		close(h.started)
		<-ctx.Done()
		close(h.cancelled)
		return ports.ExecResult{ExitCode: -1}, nil
	case "timeout":
		<-ctx.Done()
		return ports.ExecResult{ExitCode: -1, TimedOut: ctx.Err() == context.DeadlineExceeded}, nil
	case "output":
		return ports.ExecResult{Stdout: bytes.Repeat([]byte("x"), req.MaxOut), Truncated: true}, nil
	case "fail":
		return h.fixture.Exec(ctx, req)
	}
	if len(req.Argv) > 0 && (req.Cwd != "/示例" || req.Env["MARK"] != "私有参数") {
		return ports.ExecResult{}, protocol.ErrParams
	}
	return ports.ExecResult{Stdout: []byte(h.label + strings.Join(req.Argv, "|")), Stderr: []byte("提示 🐙")}, nil
}

func TestDarwinLANExecCLI(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := buildLANCLI(t, home)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	instance := filepath.Join(home, "实例")
	command, run, start := lanCommands(t, ctx, bin, home, instance)
	var requests atomic.Int32
	var drop, stall atomic.Bool
	serve := func(e *Engine, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/rpc/exec" {
			requests.Add(1)
			hold := stall.Swap(false)
			if hold || drop.Swap(false) {
				rec := httptest.NewRecorder()
				e.handlePeer(rec, r)
				if rec.Code != 200 {
					t.Error("expected completed command")
				}
				if hold {
					select {
					case <-r.Context().Done():
					case <-ctx.Done():
					}
				}
				panic(http.ErrAbortHandler)
			}
		}
		e.handlePeer(w, r)
	}
	host := execTestHost{label: "甲", started: make(chan struct{}), cancelled: make(chan struct{})}
	a, server := newLANTestPeer(t, ctx, host, serve)
	b, _ := newLANTestPeer(t, ctx, execTestHost{label: "乙"}, serve)
	ac, bc := a.store.Settings(), b.store.Settings()
	run("", "ERR_NODE_UNREACHABLE", "mcp", "--exec")
	stop := start()
	run("", "ERR_UNAVAILABLE", "mcp", "--exec")
	run("{}", "ERR_UNAVAILABLE", "v2", "exec", "-")
	run(ac.LANCode(a.addr), "", "hosts", "add", "-", "--alias", "开发机")
	run(bc.LANCode(b.addr), "", "hosts", "add", "-", "--alias", "构建机")
	stop()
	run("", "ERR_INVALID_PARAMS", "serve", "--allow-exec", "开发机")
	run("", "ERR_UNKNOWN_HOST", "serve", "--allow-exec", config.NodeID([]byte("unknown")))
	run("", "ERR_INVALID_PARAMS", "serve", "--allow-exec", ac.NodeID, "--file-dir", home)
	stop = start("--allow-exec", ac.NodeID)
	execCLI := func(raw, want string) string {
		t.Helper()
		return run(raw, want, "v2", "exec", "-")
	}
	const simple = `{"host":"开发机","command":"ok"}`
	run("", "ERR_UNAVAILABLE", "v2", "exec", simple)
	execCLI(`{"host":"构建机","command":"ok"}`, "ERR_UNAVAILABLE")
	execCLI(`{"host":"未知","command":"ok"}`, "ERR_UNKNOWN_HOST")
	for _, raw := range []string{
		`{"command":"ok"}`, `{"host":"local","command":"ok"}`, `{"host":"开发机","host":"local","command":"ok"}`,
		`{"host":"开发机","Host":"local","command":"ok"}`, `{"host":"开发机","command":"ok","argv":[]}`,
		`{"host":"开发机","argv":[null]}`, `{"host":"开发机","argv":[""]}`, `{"host":"开发机","command":"\ufffd"}`,
		`{"host":"开发机","command":"ok","timeout_sec":3601}`, `{"host":"开发机","command":"ok","timeout_sec":0}`,
		`{"host":"开发机","command":"ok","env":{"KEY":null}}`, `{"host":"开发机","command":"ok","visible":true}`,
	} {
		execCLI(raw, "ERR_INVALID_PARAMS")
	}
	run("", "", "hosts", "rm", "开发机")
	execCLI(simple, "ERR_UNKNOWN_HOST")
	run("", "", "hosts", "rm", "构建机")
	run(bc.LANCode(b.addr), "", "hosts", "add", "-", "--alias", "开发机")
	execCLI(simple, "ERR_UNAVAILABLE")
	if requests.Load() != 0 {
		t.Fatal("denied command reached peer")
	}
	run("", "", "hosts", "rm", "开发机")
	run(ac.LANCode(a.addr), "", "hosts", "add", "-", "--alias", "开发机")
	run(bc.LANCode(b.addr), "", "hosts", "add", "-", "--alias", "构建机")
	execCLI(simple, "ERR_UNAVAILABLE")
	stop()
	t.Log("default denial, invalid inputs, paired but ungranted ID, removal and alias reassignment blocked before transmission")

	stop = start("--listen", "127.0.0.1:0", "--allow-exec", ac.NodeID, "--allow-exec", bc.NodeID)
	rt, err := localapi.Client(fixture{}, instance)
	if err != nil || !rt.LANExec || rt.LANFiles {
		t.Fatal("wrong runtime mode")
	}
	checkExecBoundaries(t, ctx, rt, run("", "", "hosts", "code"))
	run("", "ERR_UNAVAILABLE", "mcp", "--files")
	run("", "ERR_INVALID_PARAMS", "mcp", "--exec", "--files")
	init := initialize + "\n" + initialized + "\n"
	list := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n"
	if strings.Contains(run(init+list, "", "mcp"), `"exec"`) {
		t.Fatal("default stdio exposed exec")
	}
	if !strings.Contains(run("", "", "v2", "settings"), `"easytier_enabled":false`) {
		t.Fatal("mesh enabled")
	}

	cmd := command("mcp", "--instance-dir", instance, "--exec")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	scan := bufio.NewScanner(out)
	read := func(id int) string {
		t.Helper()
		var frame struct{ ID int }
		if !scan.Scan() || json.Unmarshal(scan.Bytes(), &frame) != nil || frame.ID != id {
			t.Fatal("wrong or missing stdio frame", id)
		}
		for _, secret := range []string{ac.Token, bc.Token, rt.Token, "私有参数", "\uFFFD"} {
			if strings.Contains(scan.Text(), secret) {
				t.Fatal("sensitive or invalid response")
			}
		}
		return scan.Text()
	}
	io.WriteString(in, init+list)
	read(1)
	if catalog := read(2); !strings.Contains(catalog, `"exec"`) || strings.Contains(catalog, "fs_transfer") {
		t.Fatal("wrong catalog")
	}
	send := json.NewEncoder(in).Encode
	call := func(id int, args result) {
		t.Helper()
		if err := send(result{"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": result{"name": "exec", "arguments": args}}); err != nil {
			t.Fatal(err)
		}
	}
	call(3, result{"host": "开发机", "command": "hold"})
	select {
	case <-host.started:
	case <-ctx.Done():
		t.Fatal("first request not started")
	}
	call(4, result{"host": bc.NodeID, "argv": []string{"样本", "空 格", "$* 🐙"}, "cwd": "/示例", "env": []string{"MARK=私有参数"}})
	if reply := read(4); !strings.Contains(reply, "乙样本|空 格|$* 🐙") || !strings.Contains(reply, "提示 🐙") {
		t.Fatal("concurrent response mixed")
	}
	if err := send(result{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": result{"requestId": 3}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-host.cancelled:
	case <-ctx.Done():
		t.Fatal("cancellation not propagated")
	}
	call(5, result{"host": "开发机", "command": "fail"})
	if reply := read(5); !strings.Contains(reply, "boom") || !strings.Contains(reply, `exit_code\":2`) {
		t.Fatal("lost exit code")
	}
	in.Close()
	if scan.Scan() || scan.Err() != nil || cmd.Wait() != nil {
		t.Fatal("unexpected reply after cancellation")
	}
	t.Log("two overlapping peers, distinct IDs, Unicode argv, env, stderr, cancellation and nonzero exit preserved")

	if got := execCLI(`{"host":"开发机","command":"timeout","timeout_sec":1}`, ""); !strings.Contains(got, `"timed_out":true`) {
		t.Fatal("missing remote timeout receipt")
	}
	var limited struct {
		Stdout    string
		Truncated bool
	}
	if json.Unmarshal([]byte(execCLI(`{"host":"开发机","command":"output"}`, "")), &limited) != nil || !limited.Truncated || len(limited.Stdout) != maxExecOutputBytes {
		t.Fatal("output limit")
	}
	before := requests.Load()
	drop.Store(true)
	execCLI(simple, "ERR_OUTCOME_UNKNOWN")
	if requests.Load() != before+1 {
		t.Fatal("lost receipt replayed")
	}
	before = requests.Load()
	stall.Store(true)
	execCLI(`{"host":"开发机","command":"ok","timeout_sec":1}`, "ERR_OUTCOME_UNKNOWN")
	if requests.Load() != before+1 {
		t.Fatal("transport timeout replayed")
	}
	if err := b.resetToken(); err != nil {
		t.Fatal(err)
	}
	execCLI(`{"host":"构建机","command":"ok"}`, "ERR_AUTH")
	server.Close()
	execCLI(simple, "ERR_NODE_UNREACHABLE")
	raw := run("", "", "audit", "--action", "exec")
	for _, secret := range []string{ac.Token, bc.Token, rt.Token, "私有参数", "空 格", "/示例", "hold", "提示 🐙"} {
		if strings.Contains(raw, secret) {
			t.Fatal("sensitive audit")
		}
	}
	var events []audit.Event
	if json.Unmarshal([]byte(raw), &events) != nil {
		t.Fatal("audit")
	}
	unknown := map[string]int{}
	for _, event := range events {
		if event.Direction == audit.DirectionOutbound && event.Host == ac.NodeID && event.ErrorCode == "ERR_OUTCOME_UNKNOWN" {
			unknown[event.Source]++
		}
	}
	if unknown["cli"] != 2 || unknown["mcp"] != 1 {
		t.Fatal("missing or duplicate unknown outcome audit")
	}
	stop()
	stop = start()
	run("", "ERR_UNAVAILABLE", "mcp", "--exec")
	execCLI(simple, "ERR_UNAVAILABLE")
	stop()
	t.Log("remote and transport timeout, 512 KiB output, one request on receipt loss, unknown audits, token reset, offline, redaction and grant expiry passed")
}

func checkExecBoundaries(t *testing.T, ctx context.Context, rt localapi.Runtime, rawCode string) {
	t.Helper()
	code, err := config.Parse(strings.TrimSpace(rawCode))
	if err != nil {
		t.Fatal("bad code")
	}
	tr := &http.Transport{TLSClientConfig: pinnedTLSConfig(code.NodeID)}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+code.LANAddr+"/v2/rpc/exec", strings.NewReader(`{"command":"ok"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+code.Token)
	res, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != 400 || !bytes.Contains(raw, []byte("ERR_UNAVAILABLE")) {
		t.Fatal("inbound exec enabled")
	}
	bad := rt
	bad.Token = config.Secret()
	if _, err = bad.Call(ctx, "mcp", "exec", nil); err == nil || err.Error() != "ERR_AUTH" {
		t.Fatal("local authentication")
	}
	for _, action := range []string{"settings", "shutdown", "fs_transfer", "process_start", "pty_open", "audit_query"} {
		if _, err = rt.Call(ctx, "mcp", action, nil); err == nil || err.Error() != "ERR_UNAVAILABLE" {
			t.Fatal("unexpected MCP access", action)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = rt.Call(cancelled, "cli", "exec", nil); err != protocol.ErrCancelled {
		t.Fatal("pre-cancelled request")
	}
}
