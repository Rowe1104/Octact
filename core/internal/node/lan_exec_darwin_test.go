//go:build arm64 && !ios

package node

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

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
	if req.MaxOut != maxExecOutputBytes+3 {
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
	case "private-dual":
		// Fill both streams exactly, including characters escaped by both JSON layers.
		full := func(tag, tail string) []byte {
			prefix := h.label + tag + "\"\n"
			return []byte(prefix + strings.Repeat("&", maxExecOutputBytes-len(prefix)-len(tail)) + tail)
		}
		return ports.ExecResult{ExitCode: 7, Stdout: full("private-out", "中"), Stderr: full("private-err", "🐙")}, nil
	case "private-expand":
		// Under the raw byte cap, but console decoding puts the last rune
		// across the UTF-8 boundary in each stream.
		wide := func(ch, tail string) []byte {
			raw := []byte{0xff, 0xfe}
			for _, u := range utf16.Encode([]rune(h.label + strings.Repeat(ch, maxExecOutputBytes/3-1) + tail)) {
				raw = binary.LittleEndian.AppendUint16(raw, u)
			}
			return raw
		}
		return ports.ExecResult{ExitCode: 8, Stdout: wide("文", "中"), Stderr: wide("字", "🐙")}, nil
	case "private-aligned", "private-split":
		// A 524286-byte control and the same prefix cut two bytes into
		// the next rune at 524288. Both streams report truncation.
		n := maxExecOutputBytes / 3
		if req.Command == "private-aligned" {
			req.MaxOut = n * 3
		}
		host := cappedExecHost{stdout: strings.Repeat("文", n+1), stderr: strings.Repeat("字", n+1)}
		return host.Exec(ctx, req)
	case "private-gb":
		// GB18030 路 repeated, then 涓汉. Only the last byte rules out UTF-8.
		raw := strings.Repeat("\xc2\xb7", maxExecOutputBytes/2-1) + "\xe4\xb8\xba\xba"
		return cappedExecHost{stdout: raw, stderr: raw}.Exec(ctx, req)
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
	// One '&' expands to six JSON bytes plus a second backslash in MCP text.
	scan.Buffer(nil, 2*7*maxExecOutputBytes+4096)
	read := func(id int) string {
		t.Helper()
		var frame struct{ ID int }
		if !scan.Scan() {
			t.Fatalf("reading stdio frame %d: %v", id, scan.Err())
		}
		if json.Unmarshal(scan.Bytes(), &frame) != nil || frame.ID != id {
			t.Fatal("wrong or missing stdio frame", id)
		}
		for _, secret := range []string{ac.Token, bc.Token, rt.Token, "私有参数", "\uFFFD"} {
			if bytes.Contains(scan.Bytes(), []byte(secret)) {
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
	checkDualExecOutput(t, ctx, rt, execCLI, call, read, &requests)
	call(10, result{"host": "开发机", "command": "fail"})
	if reply := read(10); !strings.Contains(reply, "boom") || !strings.Contains(reply, `exit_code\":2`) {
		t.Fatal("lost exit code")
	}
	in.Close()
	if scan.Scan() || scan.Err() != nil || cmd.Wait() != nil {
		t.Fatal("unexpected reply after cancellation")
	}
	t.Log("two overlapping peers, distinct IDs, Unicode argv, env, stderr, cancellation, unique replies and same-session small request after large frames passed")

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
	for _, secret := range []string{ac.Token, bc.Token, rt.Token, "私有参数", "空 格", "/示例", "hold", "提示 🐙", "private-", "文文文", "字字字"} {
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

func checkDualExecOutput(t *testing.T, ctx context.Context, rt localapi.Runtime,
	execCLI func(string, string) string, call func(int, result), read func(int) string, requests *atomic.Int32,
) {
	t.Helper()
	const limit = 512 << 10
	full := func(tag, tail string) string {
		head := "甲private-" + tag + "\"\n"
		return head + strings.Repeat("&", limit-len(head)-len(tail)) + tail
	}
	for i, tc := range []struct {
		host, command, stdout, stderr string
		exit                          int
		truncated                     bool
	}{
		{"开发机", "private-dual", full("out", "中"), full("err", "🐙"), 7, false},
		{"构建机", "private-expand", "乙" + strings.Repeat("文", limit/3-1), "乙" + strings.Repeat("字", limit/3-1), 8, true},
		{"开发机", "private-aligned", strings.Repeat("文", limit/3), strings.Repeat("字", limit/3), 0, true},
		{"开发机", "private-split", strings.Repeat("文", limit/3), strings.Repeat("字", limit/3), 0, true},
		{"开发机", "private-gb", strings.Repeat("路", limit/3), strings.Repeat("路", limit/3), 0, true},
	} {
		args := result{"host": tc.host, "command": tc.command}
		data, _ := json.Marshal(args)
		before := requests.Load()
		check := func(path string, raw []byte, frameBytes int) {
			t.Helper()
			var got struct {
				Stdout, Stderr string
				Exit           int `json:"exit_code"`
				Truncated      *bool
				TimedOut       bool `json:"timed_out"`
			}
			if json.Unmarshal(raw, &got) != nil || got.Stdout != tc.stdout || got.Stderr != tc.stderr ||
				got.Exit != tc.exit || got.Truncated == nil || *got.Truncated != tc.truncated || got.TimedOut {
				t.Fatalf("%s case %d: invalid dual-stream receipt", path, i)
			}
			before++
			if requests.Load() != before {
				t.Fatalf("%s case %d: missing or repeated command", path, i)
			}
			t.Logf("%s case=%d frame=%d stdout=%d stderr=%d exit=%d truncated=%t requests=1", path, i, frameBytes, len(got.Stdout), len(got.Stderr), got.Exit, *got.Truncated)
		}
		cli := execCLI(string(data), "")
		check("CLI", []byte(cli), len(cli))
		api, err := rt.Call(ctx, "cli", "exec", data)
		if err != nil {
			t.Fatal("local API failed")
		}
		check("API", api, len(api))
		id := 5 + i
		call(id, args)
		frame := read(id)
		var msg struct {
			Result struct {
				IsError bool
				Content []struct{ Type, Text string }
			}
		}
		if json.Unmarshal([]byte(frame), &msg) != nil || msg.Result.IsError || len(msg.Result.Content) != 1 || msg.Result.Content[0].Type != "text" {
			t.Fatal("expected one MCP text receipt")
		}
		check("MCP", []byte(msg.Result.Content[0].Text), len(frame)+1)
	}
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
