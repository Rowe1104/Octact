//go:build arm64 && !ios

package node

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/localapi"
)

// Exercise the real Darwin executable and the production v2 peer handler.
// Delays at the transport boundary make overlaps and cancellations observable.
func TestDarwinLANFileCLI(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := buildLANCLI(t, home)

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	instance, local := filepath.Join(home, "实例"), filepath.Join(home, "收发")
	remoteA, remoteB := filepath.Join(home, "甲 🐙"), filepath.Join(home, "乙")
	for _, d := range []string{local, remoteA, remoteB} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	payload := bytes.Repeat([]byte("binary-private-正文\x00\xff"), 32000)
	put := func(p string, b []byte) {
		t.Helper()
		if err := os.WriteFile(p, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	remoteFile, slow := filepath.Join(remoteB, "文档"), filepath.Join(remoteB, "慢")
	put(remoteFile, payload)
	put(slow, payload)
	put(filepath.Join(local, "源 🐙"), payload)
	put(filepath.Join(local, "空"), nil)
	put(filepath.Join(remoteA, "空"), nil)
	put(filepath.Join(remoteA, "已有"), []byte("keep"))
	slowDir := filepath.Join(remoteA, "slow")
	if err := os.Mkdir(slowDir, 0700); err != nil {
		t.Fatal(err)
	}
	large := filepath.Join(local, "大")
	put(large, nil)
	if err := os.Truncate(large, 64<<20); err != nil {
		t.Fatal(err)
	}
	gate := &fileGates{
		remoteFile: remoteFile, remoteA: remoteA, slowDir: slowDir, slow: slow,
		barrier: make(chan struct{}, 2), release: make(chan struct{}), stalled: make(chan struct{}),
		startedPUT: make(chan struct{}), releasePUT: make(chan struct{}), finishedPUT: make(chan struct{}),
	}
	a, serverA := gate.peer(t, ctx)
	b, _ := gate.peer(t, ctx)
	ac, bc := a.store.Settings(), b.store.Settings()
	command, run, start := lanCommands(t, ctx, bin, home, instance)
	run("", "ERR_NODE_UNREACHABLE", "mcp", "--files")
	stop := start()
	run("", "ERR_UNAVAILABLE", "mcp", "--files")
	run("{}", "ERR_UNAVAILABLE", "v2", "fs_transfer", "-")
	run(ac.LANCode(a.addr), "", "hosts", "add", "-", "--alias", "甲")
	run(bc.LANCode(b.addr), "", "hosts", "add", "-", "--alias", "乙")
	stop()
	run("", "ERR_INVALID_PARAMS", "serve", "--file-dir", local, "--upload", ac.NodeID, "../源", remoteA)
	run("", "ERR_IO", "serve", "--file-dir", instance, "--upload", ac.NodeID, "config.json", remoteA)
	run("", "ERR_UNKNOWN_HOST", "serve", "--file-dir", local, "--upload", config.NodeID([]byte("unknown")), "空", remoteA)
	stop = start("--listen", "127.0.0.1:0", "--file-dir", local,
		"--upload", ac.NodeID, "大", slowDir, "--upload", bc.NodeID, "空", remoteB,
		"--upload", ac.NodeID, "源 🐙", remoteA, "--upload", ac.NodeID, "空", remoteA,
		"--download", bc.NodeID, remoteFile, "下载", "--download", bc.NodeID, slow, "取消",
		"--download", ac.NodeID, filepath.Join(remoteA, "空"), "空回读", "--download", bc.NodeID, remoteB, "目录",
		"--upload", ac.NodeID, "空", filepath.Join(remoteA, "已有"))
	rt, err := localapi.Client(fixture{}, instance)
	if err != nil || !rt.LANFiles {
		t.Fatal("missing runtime capability")
	}
	checkFileBoundaries(t, ctx, rt, run("", "", "hosts", "code"))
	init := initialize + "\n" + initialized + "\n"
	list := "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}\n"
	if strings.Contains(run(init+list, "", "mcp"), "fs_transfer") {
		t.Fatal("default catalog expanded")
	}
	cmd := command("mcp", "--files")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	scan := bufio.NewScanner(out)
	read := func() string {
		t.Helper()
		if !scan.Scan() || !json.Valid(scan.Bytes()) || strings.Contains(scan.Text(), ac.Token) || strings.Contains(scan.Text(), bc.Token) || strings.Contains(scan.Text(), "binary-private") {
			t.Fatal("invalid or sensitive response")
		}
		return scan.Text()
	}
	io.WriteString(in, init+list)
	read()
	catalog := read()
	if !strings.Contains(catalog, "fs_transfer") || strings.Contains(catalog, "fs_read") || strings.Contains(catalog, "gui_") || strings.Contains(catalog, "sync-1") {
		t.Fatal("unexpected file discovery")
	}
	args := func(from, src, to, dst string) result {
		return result{"from_host": from, "from_path": src, "to_host": to, "to_path": dst}
	}
	call := func(id int, name string, p result) {
		t.Helper()
		if err := json.NewEncoder(in).Encode(result{"jsonrpc": "2.0", "method": "tools/call", "id": id, "params": result{"name": name, "arguments": p}}); err != nil {
			t.Fatal(err)
		}
	}
	call(3, "fs_transfer", args("local", "源 🐙", "甲", remoteA))
	call(4, "fs_transfer", args("乙", remoteFile, "local", "下载"))
	for range 2 {
		select {
		case <-gate.barrier:
		case <-ctx.Done():
			t.Fatal("two targets did not overlap")
		}
	}
	close(gate.release)
	check := func(raw, dir string, want []byte) { t.Helper(); checkTransferredFile(t, raw, dir, local, want) }
	expected := map[int]string{3: remoteA, 4: local}
	for range 2 {
		var r struct {
			ID     int
			Result struct{ Content []struct{ Text string } }
		}
		if json.Unmarshal([]byte(read()), &r) != nil || len(r.Result.Content) != 1 || expected[r.ID] == "" {
			t.Fatal("unexpected response")
		}
		check(r.Result.Content[0].Text, expected[r.ID], payload)
		delete(expected, r.ID)
	}
	t.Log("two concurrent targets, native CLI stdio, v2 stream, UTF-8, SHA-256 passed")
	transfer := func(p result, want string) string {
		t.Helper()
		data, _ := json.Marshal(p)
		return run(string(data), want, "v2", "fs_transfer", "-")
	}
	empty := args("local", "空", "甲", remoteA)
	check(transfer(empty, ""), remoteA, nil)
	if err := os.Chmod(filepath.Join(local, "空"), 0644); err != nil {
		t.Fatal(err)
	}
	transfer(empty, "ERR_IO")
	if err := os.Chmod(filepath.Join(local, "空"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(local, "源 🐙"), filepath.Join(local, "旧源")); err != nil {
		t.Fatal(err)
	}
	put(filepath.Join(local, "源 🐙"), []byte("replacement"))
	transfer(args("local", "源 🐙", "甲", remoteA), "ERR_IO")
	check(transfer(args("甲", filepath.Join(remoteA, "空"), "local", "空回读"), ""), local, nil)
	transfer(args("乙", remoteFile, "local", "下载"), "ERR_IO")
	transfer(args("乙", remoteB, "local", "目录"), "ERR_INVALID_PARAMS")
	transfer(args("local", "空", "甲", filepath.Join(remoteA, "已有")), "ERR_IO")
	if old, _ := os.ReadFile(filepath.Join(remoteA, "已有")); string(old) != "keep" {
		t.Fatal("overwritten remote file")
	}
	transfer(args("local", "空", "乙", remoteA), "ERR_UNAVAILABLE")
	transfer(args("乙", remoteFile, "local", "../越界"), "ERR_UNAVAILABLE")
	transfer(args("甲", "空", "乙", remoteA), "ERR_INVALID_PARAMS")
	transfer(args("local", "空", "local", "副本"), "ERR_INVALID_PARAMS")
	call(5, "fs_transfer", args("乙", slow, "local", "取消"))
	for {
		parts, _ := filepath.Glob(filepath.Join(local, ".octact-*"))
		if len(parts) == 1 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("missing staging file")
		case <-time.After(10 * time.Millisecond):
		}
	}
	io.WriteString(in, "{\"jsonrpc\":\"2.0\",\"method\":\"notifications/cancelled\",\"params\":{\"requestId\":5}}\n")
	select {
	case <-gate.stalled:
	case <-ctx.Done():
		t.Fatal("cancellation lost")
	}
	call(6, "host_status", result{"host": "甲"})
	if reply := read(); !strings.Contains(reply, ac.NodeID) || !strings.Contains(reply, "\"id\":6") {
		t.Fatal("status after cancellation")
	}
	call(7, "fs_transfer", args("local", "大", "甲", slowDir))
	select {
	case <-gate.startedPUT:
	case <-ctx.Done():
		t.Fatal("upload did not start")
	}
	if err := json.NewEncoder(in).Encode(result{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": result{"requestId": 7}}); err != nil {
		t.Fatal(err)
	}
	for {
		records, err := rt.Call(ctx, "cli", "audit_query", json.RawMessage(`{"action":"fs_transfer"}`))
		if err == nil && bytes.Count(records, []byte("ERR_CANCELLED")) >= 2 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("upload cancellation lost")
		case <-time.After(10 * time.Millisecond):
		}
	}
	close(gate.releasePUT)
	select {
	case <-gate.finishedPUT:
	case <-ctx.Done():
		t.Fatal("upload did not drain")
	}
	if entries, err := os.ReadDir(slowDir); err != nil || len(entries) != 0 {
		t.Fatal("cancelled upload left remote files")
	}
	t.Log("explicit cancellation in both directions, no remote partial or publication")
	in.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := b.resetToken(); err != nil {
		t.Fatal(err)
	}
	transfer(args("乙", remoteFile, "local", "下载"), "ERR_AUTH")
	transfer(args("local", "空", "乙", remoteB), "ERR_AUTH")
	if files, err := os.ReadDir(remoteB); err != nil || len(files) != 2 {
		t.Fatal("rejected upload left files")
	}
	serverA.Close()
	transfer(empty, "ERR_NODE_UNREACHABLE")
	if !strings.Contains(run("", "", "v2", "settings"), "\"easytier_enabled\":false") {
		t.Fatal("unexpected mesh")
	}
	audit := run("", "", "audit", "--action", "fs_transfer")
	for _, secret := range []string{ac.Token, bc.Token, rt.Token, remoteA, remoteB, "源 🐙", "binary-private"} {
		if strings.Contains(audit, secret) {
			t.Fatal("sensitive audit")
		}
	}
	for _, field := range []string{"outbound", "mcp", "cli", "ERR_CANCELLED", ac.NodeID, bc.NodeID} {
		if !strings.Contains(audit, field) {
			t.Fatal("missing audit field", field)
		}
	}
	stop()
	if parts, _ := filepath.Glob(filepath.Join(local, ".octact-*")); len(parts) != 0 {
		t.Fatal("staging leak")
	}
	if _, err := os.Stat(filepath.Join(local, "取消")); !os.IsNotExist(err) {
		t.Fatal("published after cancellation")
	}
	t.Log("empty files, inbound denial, scope, changed permissions and identity, I/O failure, cancellation, revocation, offline, status, redaction and cleanup passed")
}

// Withhold only the receipt. Every fault is injected after the real peer
// handler has accepted the full archive, published it and returned success.
func TestDarwinLANUploadReceipt(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := buildLANCLI(t, home)
	for _, mode := range []string{"disconnect", "interrupt", "mcp", "idle_timeout"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "idle_timeout" && testing.Short() {
				t.Skip("uses the real transfer idle timeout")
			}
			ctx, cancel := context.WithTimeout(t.Context(), transferIdle+15*time.Second)
			defer cancel()
			local, remote, instance := filepath.Join(home, mode), filepath.Join(home, mode+"-peer"), filepath.Join(home, mode+"-state")
			payload := []byte("回执测试")
			if os.Mkdir(local, 0700) != nil || os.Mkdir(remote, 0700) != nil || os.WriteFile(filepath.Join(local, "源"), payload, 0600) != nil {
				t.Fatal("fixture")
			}
			committed := make(chan struct{}, 1)
			var puts atomic.Int32
			gate := fileGates{holdPUT: func(e *Engine, r *http.Request) {
				puts.Add(1)
				rec := httptest.NewRecorder()
				e.handlePeer(rec, r)
				path := r.URL.Query().Get("path")
				if rec.Code != 200 || filepath.Dir(path) != remote {
					t.Error("peer did not publish")
					return
				}
				if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, payload) {
					t.Error("wrong committed bytes")
					return
				}
				select {
				case committed <- struct{}{}:
				case <-ctx.Done():
					return
				}
				if mode == "disconnect" {
					panic(http.ErrAbortHandler)
				}
				select {
				case <-r.Context().Done():
				case <-ctx.Done():
				}
			}}
			e, _ := gate.peer(t, ctx)
			cfg := e.store.Settings()
			command, run, start := lanCommands(t, ctx, bin, home, instance)
			stop := start()
			run(cfg.LANCode(e.addr), "", "hosts", "add", "-", "--alias", "lab")
			stop()
			stop = start("--file-dir", local, "--upload", cfg.NodeID, "源", remote)
			defer stop()
			args := result{"from_host": "local", "from_path": "源", "to_host": "lab", "to_path": remote}
			data, _ := json.Marshal(args)
			rt, err := localapi.Client(fixture{}, instance)
			if err != nil {
				t.Fatal(err)
			}
			stopped, stopCall := context.WithCancel(ctx)
			stopCall()
			if _, err := rt.Call(stopped, "cli", "fs_transfer", data); err == nil || err.Error() != "ERR_CANCELLED" || puts.Load() != 0 {
				t.Fatal("pre-cancelled transfer reached the peer or lost its cancellation")
			}
			waitCommit := func() {
				t.Helper()
				select {
				case <-committed:
				case <-ctx.Done():
					t.Fatal("no remote commit")
				}
			}
			source := "cli"
			if mode == "mcp" {
				source = "mcp"
				cmd := command("mcp", "--files")
				in, err := cmd.StdinPipe()
				if err != nil {
					t.Fatal(err)
				}
				var frames bytes.Buffer
				cmd.Stdout = &frames
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				io.WriteString(in, initialize+"\n"+initialized+"\n")
				send := json.NewEncoder(in).Encode
				if err := send(result{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": result{"name": "fs_transfer", "arguments": args}}); err != nil {
					t.Fatal(err)
				}
				waitCommit()
				if err := send(result{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": result{"requestId": 2}}); err != nil {
					t.Fatal(err)
				}
				if err := send(result{"jsonrpc": "2.0", "id": 3, "method": "ping"}); err != nil {
					t.Fatal(err)
				}
				in.Close()
				if err := cmd.Wait(); err != nil {
					t.Fatal(err)
				}
				lines := bytes.Split(bytes.TrimSpace(frames.Bytes()), []byte("\n"))
				if len(lines) != 2 || !bytes.Contains(lines[0], []byte(`"id":1`)) || !bytes.Contains(lines[1], []byte(`"id":3`)) {
					t.Error("unexpected response to cancelled request")
				}
			} else {
				cmd := command("v2", "fs_transfer", "-")
				cmd.Stdin = bytes.NewReader(data)
				var stdout, diag bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &diag
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				waitCommit()
				if mode == "interrupt" {
					if err := cmd.Process.Signal(os.Interrupt); err != nil {
						t.Fatal(err)
					}
				}
				if err := cmd.Wait(); err == nil || cmd.ProcessState.ExitCode() != 50 || stdout.Len() != 0 || diag.String() != "ERR_OUTCOME_UNKNOWN\n" {
					t.Errorf("CLI after commit: exit=%v, stderr bytes=%d", err, diag.Len())
				}
			}
			for {
				raw, err := rt.Call(ctx, "cli", "audit_query", json.RawMessage(`{"action":"fs_transfer"}`))
				var events []audit.Event
				if err != nil || json.Unmarshal(raw, &events) != nil {
					t.Fatal("audit query failed")
				}
				if len(events) > 0 {
					ev := events[0]
					if len(events) != 1 || ev.Source != source || ev.Host != cfg.NodeID || ev.Direction != audit.DirectionOutbound || ev.ErrorCode != "ERR_OUTCOME_UNKNOWN" {
						t.Errorf("audit after commit: count=%d code=%s", len(events), ev.ErrorCode)
					}
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("missing audit")
				case <-time.After(10 * time.Millisecond):
				}
			}
			if entries, err := os.ReadDir(remote); err != nil || len(entries) != 1 || puts.Load() != 1 {
				t.Fatal("upload replay or partial file")
			}
		})
	}
}

func buildLANCLI(t *testing.T, home string) string {
	t.Helper()
	bin := filepath.Join(home, "octact")
	buildArgs := []string{"build", "-mod=readonly", "-trimpath", "-o", bin}
	if NativeOnly {
		buildArgs = append(buildArgs, "-tags=octact_native")
	}
	cgo := "0"
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "-race" && setting.Value == "true" {
				buildArgs = append(buildArgs, "-race")
				cgo = "1"
				t.Log("instrumenting native CLI subprocesses for race detection")
			}
		}
	}
	build := exec.CommandContext(t.Context(), "go", append(buildArgs, "../../../platform/darwin")...)
	build.Env = append(os.Environ(), "CGO_ENABLED="+cgo, "GOPROXY=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}

	return bin
}

type fileGates struct {
	holdPUT                                                        func(*Engine, *http.Request)
	remoteFile, remoteA, slowDir, slow                             string
	barrier, release, startedPUT, releasePUT, finishedPUT, stalled chan struct{}
}

func (g *fileGates) peer(t *testing.T, ctx context.Context) (*Engine, *httptest.Server) {
	t.Helper()
	return newLANTestPeer(t, ctx, fixture{}, func(e *Engine, w http.ResponseWriter, r *http.Request) {
		if g.holdPUT != nil && r.Method == "PUT" && r.URL.Path == "/v2/stream/fs" {
			g.holdPUT(e, r)
			return
		}
		p := r.URL.Query().Get("path")
		if p != "" && (p == g.remoteFile || filepath.Dir(p) == g.remoteA && r.Method == "PUT") {
			select {
			case <-g.release:
			default:
				g.barrier <- struct{}{}
				select {
				case <-g.release:
				case <-ctx.Done():
					return
				}
			}
		}
		if filepath.Dir(p) == g.slowDir && r.Method == "PUT" {
			close(g.startedPUT)
			defer close(g.finishedPUT)
			select {
			case <-g.releasePUT:
			case <-ctx.Done():
				return
			}
		}
		if g.slow != "" && p == g.slow && e.peerAuthorized(r) {
			w.Header().Set("X-Octact-Transfer-Kind", "file")
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-ctx.Done():
			}
			close(g.stalled)
			return
		}
		e.handlePeer(w, r)
	})
}

func newLANTestPeer(t *testing.T, ctx context.Context, host Native, serve func(*Engine, http.ResponseWriter, *http.Request)) (*Engine, *httptest.Server) {
	t.Helper()

	e := New(host, t.TempDir(), "test")
	e.ctx = ctx
	store, err := config.Open(e.native, e.dir)
	if err != nil {
		t.Fatal(err)
	}
	e.store = store
	t.Cleanup(func() { store.Close() })
	if err := store.Update(func(s *config.Settings) { s.EasyTierEnabled = false }); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serve(e, w, r)
	}))
	srv.Config.ConnContext = timedPeerContext
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{store.Certificate()}, MinVersion: tls.VersionTLS13, ClientAuth: tls.RequestClientCert}
	srv.StartTLS()
	e.addr = srv.Listener.Addr().String()
	t.Cleanup(srv.Close)
	return e, srv
}

func lanCommands(t *testing.T, ctx context.Context, bin, home, instance string) (func(...string) *exec.Cmd, func(string, string, ...string) string, func(...string) func()) {
	command := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env = []string{"HOME=" + home, "OCTACT_HOME=" + instance, "TMPDIR=" + home, "GORACE=atexit_sleep_ms=0"}
		return cmd
	}
	run := func(input, want string, args ...string) string {
		t.Helper()
		cmd := command(args...)
		var diag bytes.Buffer
		cmd.Stderr = &diag
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.Output()
		if want != "" {
			if err == nil || len(out) != 0 || diag.String() != want+"\n" {
				t.Fatalf("%s: expected %s; exit=%v", args[0], want, err)
			}
		} else if err != nil || diag.Len() != 0 {
			t.Fatalf("%s: exit=%v, stderr bytes=%d", args[0], err, diag.Len())
		}
		return string(out)
	}
	start := func(args ...string) func() {
		t.Helper()
		cmd := command(append([]string{"serve"}, args...)...)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		for {
			if _, err := localapi.Client(fixture{}, instance); err == nil {
				break
			}
			select {
			case err := <-done:
				t.Fatal("serve exited", err)
			case <-time.After(10 * time.Millisecond):
			}
		}
		return func() {
			run("", "", "v2", "shutdown")
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(instance, "runtime.json")); !os.IsNotExist(err) {
				t.Fatal("runtime survived shutdown")
			}
		}
	}

	return command, run, start
}

func checkFileBoundaries(t *testing.T, ctx context.Context, rt localapi.Runtime, rawCode string) {
	t.Helper()
	code, err := config.Parse(strings.TrimSpace(rawCode))
	if err != nil {
		t.Fatal("bad LAN code")
	}
	tr := &http.Transport{TLSClientConfig: pinnedTLSConfig(code.NodeID)}
	defer tr.CloseIdleConnections()
	for _, method := range []string{"GET", "PUT"} {
		req, err := http.NewRequestWithContext(ctx, method, "https://"+code.LANAddr+"/v2/stream/fs?path=ignored", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+code.Token)
		res, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != 400 || !bytes.Contains(raw, []byte("ERR_UNAVAILABLE")) {
			t.Fatal("inbound files enabled")
		}
	}
	bad := rt
	bad.Token = config.Secret()
	if _, err = bad.Call(ctx, "mcp", "fs_transfer", nil); err == nil || err.Error() != "ERR_AUTH" {
		t.Fatal("missing local authentication")
	}
	for _, action := range []string{"settings", "shutdown", "exec", "fs_read", "fs_write", "gui_act"} {
		if _, err = rt.Call(ctx, "mcp", action, nil); err == nil || err.Error() != "ERR_UNAVAILABLE" {
			t.Fatal("management exposed", action)
		}
	}
}

func checkTransferredFile(t *testing.T, raw, dir, local string, want []byte) {
	t.Helper()
	var r struct {
		ToPath string `json:"to_path"`
		SHA    string `json:"sha256"`
		Bytes  int
		Files  int
	}
	if json.Unmarshal([]byte(raw), &r) != nil || r.SHA != fmt.Sprintf("%x", sha256.Sum256(want)) || r.Bytes != len(want) || r.Files != 1 {
		t.Fatal("wrong digest or stats")
	}
	name := r.ToPath
	if dir == local {
		name = filepath.Join(dir, name)
	}
	if filepath.Dir(name) != dir {
		t.Fatal("unexpected destination")
	}
	got, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatal("wrong file or destination")
	}
}
