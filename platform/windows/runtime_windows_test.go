package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"octact/core/app"
	"octact/core/ports"
)

// These overrides live exclusively in the test executable. Only a fixed
// child entry point can run, with native image pins and a real Job Object.
type bench struct {
	recorded                 chan [2]time.Time
	receiptStart, receiptEnd time.Time
	desktop                  ports.Desktop
	platform
	dir, exe, work string
	secret         []byte
	count          atomic.Int32
	pin            string
	ready          chan struct{}
}

type benchIPC struct {
	ports.LocalIPC
	ready chan struct{}
}

func (h *bench) IPC(dir string) ports.LocalIPC { return benchIPC{h.platform.IPC(dir), h.ready} }
func (b benchIPC) Listen(id string, ep ports.IPCEndpoint) (ports.IPCListener, error) {
	l, err := b.LocalIPC.Listen(id, ep)
	if err == nil && ep == ports.EndpointAdmin {
		close(b.ready)
	}
	return l, err
}

func (h *bench) GUI(context.Context, bool) ports.Desktop { return h.desktop }
func (*bench) Desktop() string                           { return "headless" }
func (*bench) IsExclusiveTTY() bool                      { return true }
func (h *bench) Review(_ context.Context, action, detail string) bool {
	return action != "pair" || h.pin != "" && strings.HasSuffix(detail, " "+h.pin)
}
func (h *bench) RevealSecret(_ context.Context, b []byte) error {
	h.secret = slices.Clone(b)
	return nil
}
func (h *bench) ReadSecretLine(context.Context, string) ([]byte, error) {
	b := h.secret
	h.secret = nil
	return b, nil
}
func (h *bench) Isolated() (ports.Executor, string, map[string]string) { return h, h.work, nil }
func (h *bench) Execute(ctx context.Context, c ports.Command) (int64, error) {
	if len(c.Argv) != 4 || c.Argv[0] != h.exe || c.Argv[1] != "-test.run=^TestRuntimeChild$" || c.Argv[2] != "--" {
		return 0, ports.ErrProgram
	}
	h.count.Add(1)
	return executeJob(ctx, c)
}
func TestRuntimeChild(t *testing.T) {
	if !slices.Contains(os.Args, "--") {
		return
	}
	fmt.Print("中文输出")
	if os.Args[len(os.Args)-1] == "nonzero" {
		os.Exit(7)
	}
	os.Exit(0)
}

type obj = map[string]any

func encode(x any) string { b, _ := json.Marshal(x); return string(b) }
func (h *bench) run(ctx context.Context, args ...string) (int, obj) {
	var out, diag bytes.Buffer
	cmd := append([]string{"--instance-dir", h.dir, args[0], "--json"}, args[1:]...)
	if slices.Contains([]string{"policy", "sync", "log", "process", "pty", "tunnel", "audit", "gui"}, args[0]) {
		cmd = append([]string{"--instance-dir", h.dir, args[0], args[1], "--json"}, args[2:]...)
	}
	rc := app.Execute(ctx, h, cmd, io.NopCloser(strings.NewReader("")), &out, &diag)
	var r obj
	if diag.Len() != 0 || strings.Contains(out.String(), "octact://") || strings.Contains(out.String(), "tok=") || bytes.Count(out.Bytes(), []byte{'\n'}) != 1 || json.Unmarshal(out.Bytes(), &r) != nil {
		return -1, nil
	}
	return rc, r
}
func (h *bench) want(t *testing.T, want string, args ...string) obj {
	t.Helper()
	rc, r := h.run(t.Context(), args...)
	actual := "OK"
	if rc == 50 && want == "OK" && args[0] != "exec" {
		t.Fatal("unexpected failure", args[0], r["error"])
	}
	if rc < 0 {
		t.Fatal("invalid public envelope", args[0])
	}
	if e, ok := r["error"].(obj); ok {
		actual = e["message"].(string)
	}
	if want != actual || want == "OK" && rc != 0 && rc != 50 || want != "OK" && rc == 0 {
		t.Fatalf("%s got %s exit %d want %s", args[0], actual, rc, want)
	}
	if args[0] != "pending" {
		label := args[0]
		if len(args) > 1 && !strings.HasPrefix(args[1], "-") {
			label += "." + args[1]
		}
		t.Log(label, actual, "exit", rc)
	}
	res, _ := r["result"].(obj)
	return res
}
func (h *bench) ok(t *testing.T, args ...string) obj { t.Helper(); return h.want(t, "OK", args...) }
func (h *bench) launch(t *testing.T) func() {
	ctx, cancel := context.WithCancel(t.Context())
	h.ready = make(chan struct{})
	done := make(chan int, 1)
	go func() {
		done <- app.Execute(ctx, h, []string{"daemon", "--headless", "--name", filepath.Base(h.dir), "--instance-dir", h.dir}, os.Stdin, io.Discard, io.Discard)
	}()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			select {
			case rc := <-done:
				if rc != 0 {
					t.Error("daemon exited", rc)
				}
			case <-time.After(5 * time.Second):
				t.Error("daemon failed to stop")
			}
		})
	}
	t.Cleanup(stop)
	// Explicit daemon startup includes durable installation. Wait for
	// endpoint publication, not a possibly stale marker from another process.
	select {
	case <-h.ready:
	case exit := <-done:
		done <- exit
		t.Fatal("daemon initialization exit", exit)
	case <-time.After(30 * time.Second):
		t.Fatal("admin endpoint never published")
	}
	return stop
}
func (h *bench) start(t *testing.T) func() {
	stop := h.launch(t)
	r := h.ok(t, "inspect")
	if r["paused"] == true && h.pin != "" {
		h.ok(t, "resume")
		r = h.ok(t, "inspect")
	}
	if r["enabled"] != false || r["paused"] != false || r["policy_valid"] != true || r["indicator_ready"] != true ||
		r["audit_ready"] != true || r["residual_count"] != float64(0) {
		t.Fatal("unsafe initial state", r)
	}
	t.Log(filepath.Base(h.dir), "default off, unpaused, policy valid, explicit test headless")
	return stop
}
func (h *bench) pair(t *testing.T, b *bench) string {
	t.Helper()
	h.pin = b.ok(t, "identity")["fp"].(string)
	fp := h.ok(t, "identity")["fp"].(string)
	b.ok(t, "invite", "--grant", "readonly")
	if len(b.secret) == 0 {
		t.Fatal("missing reveal")
	}
	h.secret = b.secret
	b.secret = nil
	done := make(chan int, 1)
	go func() { rc, _ := h.run(t.Context(), "pair", "--name", "bench-b", "--stdin"); done <- rc }()
	for range 100 {
		list := b.ok(t, "pending")["items"].([]any)
		if len(list) > 0 {
			x := list[0].(obj)
			if x["fp"] != fp {
				t.Fatal("wrong peer")
			}
			b.ok(t, "approve", "--id", x["id"].(string), "--fp", fp)
			if rc := <-done; rc != 0 {
				t.Fatal("pair", rc)
			}
			t.Log("reveal/shown, no public URI, verified independent fingerprint, approved")
			return fp
		}
		select {
		case rc := <-done:
			t.Fatal("pair failed", rc)
		case <-time.After(15 * time.Millisecond):
		}
	}
	t.Fatal("missing pending")
	return ""
}
func (h *bench) policy(t *testing.T, pairs ...string) {
	t.Helper()
	path := filepath.Join(h.dir, "policy.yaml")
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	// Native admin editing the deployed YAML. Preserve its owner-only ACL.
	s := string(b)
	for n := 0; n < len(pairs); n += 2 {
		lines := strings.Split(s, "\n")
		found := false
		for j, line := range lines {
			key := pairs[n] + ":"
			if strings.HasPrefix(strings.TrimSpace(line), key) {
				before, _, _ := strings.Cut(line, key)
				if strings.HasSuffix(line, ":") && j+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[j+1]), "-") {
					for j+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[j+1]), "-") {
						lines = append(lines[:j+1], lines[j+2:]...)
					}
				}
				lines[j] = before + key + " " + pairs[n+1]
				found = true
				break
			}
		}
		if !found {
			t.Fatal("missing config field", pairs[n])
		}
		s = strings.Join(lines, "\n")
	}
	if e = os.WriteFile(path, []byte(s), 0600); e != nil {
		t.Fatal(e)
	}
	h.ok(t, "policy", "check")
	h.ok(t, "policy", "apply")
}
func freePort(t *testing.T) int {
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}
func TestRuntimeLoopback(t *testing.T) {
	root := fixtureRoot(t)
	exe, _ := os.Executable()
	dir := func(name string) string {
		path := filepath.Join(root, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	newHost := func(name string) *bench {
		return &bench{dir: filepath.Join(root, name), exe: exe, work: dir(name + "-work")}
	}
	a, b, c := newHost("alpha"), newHost("bravo"), newHost("charlie")
	stopA := a.start(t)
	stopB := b.start(t)
	c.start(t)
	port := freePort(t)
	addr := "127.0.0.1:" + strconv.Itoa(port)
	b.ok(t, "serve", "--listen", addr)
	fp := a.pair(t, b)
	other := c.pair(t, b)
	rows := func() map[string]int {
		m := map[string]int{}
		for _, v := range b.ok(t, "peers", "--direction", "inbound")["items"].([]any) {
			r := v.(obj)
			m[r["fp"].(string)] = int(r["generation"].(float64))
		}
		return m
	}
	orig := rows()
	if len(orig) != 2 || len(a.ok(t, "peers", "--direction", "outbound")["items"].([]any)) != 1 || len(b.ok(t, "peers", "--direction", "outbound")["items"].([]any)) != 0 {
		t.Fatal("trust direction")
	}
	b.want(t, "ERR_TARGET_DENIED", "status", "--target", "alpha")
	a.want(t, "ERR_TARGET_DENIED", "status", "--target", "bench-b")
	source, dest := dir("source"), dir("target")
	echo, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer echo.Close()
	destination := echo.Addr().(*net.TCPAddr).Port
	allow := encode([]string{echo.Addr().String()})
	a.policy(t, "allowed_destinations", allow, "outbound_targets", "[bench-b]", "local_scopes", "[readonly, exec, sync, tunnel]", "allowed_read_roots", encode([]string{source}))
	c.policy(t, "outbound_targets", "[bench-b]")
	status := func(h *bench) obj { return h.ok(t, "status", "--target", "bench-b") }
	if status(a)["node_id"] != a.pin || status(c)["node_id"] != c.pin {
		t.Fatal("wrong node")
	}
	if a.ok(t, "hosts")["items"].([]any)[0].(obj)["online"] != true {
		t.Fatal("missing cache")
	}
	if a.ok(t, "doctor", "--target", "bench-b")["tcp"] != "skipped" {
		t.Fatal("unexpected probe")
	}
	probe := func(port int, want string) string {
		r := a.want(t, want, "doctor", "--target", "bench-b", "--params", encode(obj{"endpoint": obj{"ip": "127.0.0.1", "port": port}}))
		if r == nil {
			return ""
		}
		return r["tcp"].(string)
	}
	probe(port, "ERR_TARGET_DENIED")
	closed := freePort(t)
	b.policy(t, "allow_pty", "true", "allowed_destinations", allow, "inbound_max_scopes", "[readonly, exec, sync, tunnel]", "allowed_read_roots", encode([]string{dest}), "allowed_write_roots", encode([]string{dest}), "allowed_programs", encode([]string{exe}), "allowed_endpoints", encode([]string{addr, "127.0.0.1:" + strconv.Itoa(closed)}))
	if probe(port, "OK") != "ok" || probe(closed, "OK") != "unreachable" {
		t.Fatal("doctor")
	}
	t.Log("doctor skipped, denied, ok, unreachable")
	grant := func(g int, list, want string) {
		b.want(t, want, "grant", "--generation", strconv.Itoa(g), "--fp", fp, "--scopes", list)
	}
	grant(orig[fp], "readonly,exec,sync,tunnel", "OK")
	grant(orig[fp], "readonly", "ERR_REQUEST_CONFLICT")
	if rows()[other] != orig[other] || len(status(c)["scopes"].([]any)) != 1 {
		t.Fatal("other device changed")
	}
	time.Sleep(40 * time.Millisecond)
	id := "0194b1e8-8f2a-7d3c-9c12-4a2b3c4d5e6f"
	argv := func(arg string) []string { return []string{exe, "-test.run=^TestRuntimeChild$", "--", arg} }
	run := func(arg, rid, want string) obj {
		cmd := []string{"exec", "--target", "bench-b"}
		if rid != "" {
			cmd = append(cmd, "--request-id", rid)
		}
		return a.want(t, want, append(append(cmd, "--"), argv(arg)...)...)
	}
	if run("ok", id, "OK")["stdout"] != "中文输出" {
		t.Fatal("UTF-8")
	}
	run("ok", id, "OK")
	if b.count.Load() != 1 {
		t.Fatal("replay")
	}
	run("other", id, "ERR_REQUEST_CONFLICT")
	if run("nonzero", "", "OK")["exit_code"] != float64(7) {
		t.Fatal("child exit")
	}
	run("format z:", "", "ERR_COMMAND_DENIED")
	check := func(h *bench) any {
		return h.ok(t, "request-status", "--target", "bench-b", "--params", encode(obj{"request_id": id}))["state"]
	}
	if check(a) != "succeeded" || check(c) != "unknown" {
		t.Fatal("ledger isolation")
	}
	t.Log("UTF-8, nonzero, denied command, durable duplicate count=1, other subject unknown")
	write := func(dir, name string, b []byte) {
		if e := os.WriteFile(filepath.Join(dir, name), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(source, "a.bin", bytes.Repeat([]byte{0x33}, 1<<20))
	write(source, "b.bin", bytes.Repeat([]byte{0x55}, 1<<20))
	write(dest, "keep.txt", []byte("keep"))
	write(dest, "a.bin", []byte("old"))
	syncFiles := func(root, want string) obj {
		return a.want(t, want, "sync", "apply", "--source", source, "--root", root, "--target", "bench-b")
	}
	a.terminalTest(t)
	a.tunnelTest(t, echo, destination)
	a.managedTest(t, dest, exe)
	start := time.Now()
	if len(syncFiles(dest, "OK")["matched"].([]any)) != 2 {
		t.Fatal("matched")
	}
	t.Log("2 MiB delta", time.Since(start))
	for _, name := range []string{"a.bin", "b.bin"} {
		x, e := os.ReadFile(filepath.Join(source, name))
		y, f := os.ReadFile(filepath.Join(dest, name))
		if e != nil || f != nil || sha256.Sum256(x) != sha256.Sum256(y) {
			t.Fatal("hash")
		}
		t.Logf("%s SHA256 %x MATCH", name, sha256.Sum256(y))
	}
	if len(syncFiles(dest, "OK")["matched"].([]any)) != 0 {
		t.Fatal("nonempty second delta")
	}
	if keep, e := os.ReadFile(filepath.Join(dest, "keep.txt")); e != nil || string(keep) != "keep" {
		t.Fatal("extra removed")
	}
	write(source, "blocked.db", []byte("protected"))
	syncFiles(dest, "ERR_PATH_PROTECTED")
	if e := os.Remove(filepath.Join(source, "blocked.db")); e != nil {
		t.Fatal(e)
	}
	syncFiles(root, "ERR_POLICY_PATH_DENIED")
	write(dest, "app.log", []byte("第一行\n第二行\n"))
	logfile := filepath.Join(dest, "app.log")
	tail := obj{"path": logfile, "lines": 1}
	if a.ok(t, "log", "tail", "--target", "bench-b", "--params", encode(tail))["lines"].([]any)[0] != "第二行" {
		t.Fatal("log")
	}
	ctx, end := context.WithTimeout(t.Context(), 5*time.Second)
	defer end()
	pipe, w := io.Pipe()
	done := make(chan int, 1)
	go func() {
		rc := app.Execute(ctx, a, []string{"log", "tail", "--instance-dir", a.dir, "--target", "bench-b", "--params", encode(tail), "--json", "--follow"}, os.Stdin, w, io.Discard)
		w.Close()
		done <- rc
	}()
	decoder := json.NewDecoder(pipe)
	line := func(want string) {
		var ev obj
		if decoder.Decode(&ev) != nil || ev["line"] != want {
			t.Fatal("log stream", ev)
		}
	}
	line("第二行")
	f, e := os.OpenFile(logfile, os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	_, e = f.WriteString("新行\n")
	f.Close()
	if e != nil {
		t.Fatal(e)
	}
	line("新行")
	if e = os.Rename(logfile, logfile+".old"); e != nil {
		t.Fatal(e)
	}
	var last obj
	_ = decoder.Decode(&last)
	pipe.Close()
	if rc := <-done; rc != 50 || last["ok"] != false {
		t.Fatal("rotation", rc)
	}
	t.Log("log tail, follow, append, rotation interrupted", last["error"])
	write(dest, "app.log", []byte("恢复\n"))
	if path := os.Getenv("OCTACT_E2E_BINARY"); path != "" {
		stopA()
		marker, _ := os.ReadFile(filepath.Join(a.dir, "stop"))
		t.Log("after stop", string(marker))
		mcpProcess(t, path, a.dir, argv("ok"), source, dest, tail, id, destination)
		stopA = a.start(t)
	}
	release := a.openTunnel(t, destination)
	b.ok(t, "serve", "--off")
	release()
	b.ok(t, "serve", "--listen", addr)
	if len(a.remote(t, "tunnel.list", obj{})["items"].([]any)) != 0 {
		t.Fatal("revived tunnel")
	}
	t.Log("control disconnect and reconnect: listener released and no lease revival")
	b.auditTest(t, a, dest, fp)
	release = a.openTunnel(t, destination)
	waitStop := a.follow(t, tail)
	start = time.Now()
	b.ok(t, "pause")
	took := time.Since(start)
	b.want(t, "ERR_REMOTE_PAUSED", "status")
	if took > 100*time.Millisecond {
		t.Fatal("slow pause", took)
	}
	auditDir := filepath.Join(b.dir, "audit")
	files, _ := os.ReadDir(auditDir)
	seen := false
	for range 1000 {
		for _, f := range files {
			buf, _ := os.ReadFile(filepath.Join(auditDir, f.Name()))
			if bytes.Contains(buf, []byte("tok=")) || bytes.Contains(buf, []byte("octact://")) || bytes.Contains(buf, []byte(fp)) {
				t.Fatal("audit leak")
			}
			seen = seen || bytes.Contains(buf, []byte("admin.pause"))
		}
		if seen {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !seen {
		t.Fatal("pause audit")
	}
	t.Log("stop round trip", took, "audit observed by", time.Since(start))
	waitStop()
	release()
	b.ok(t, "pause")
	b.want(t, "ERR_REMOTE_PAUSED", "invite", "--grant", "readonly")
	b.ok(t, "resume")
	status(a)
	release = a.openTunnel(t, destination)
	waitRevoke := a.follow(t, tail)
	grant(rows()[fp], "readonly", "OK")
	waitRevoke()
	release()
	time.Sleep(50 * time.Millisecond)
	if check(a) != "unknown" {
		t.Fatal("old generation visible")
	}
	run("ok", "", "ERR_SCOPE_DENIED")
	syncFiles(dest, "ERR_SCOPE_DENIED")
	b.ok(t, "revoke", "--fp", fp)
	// Wait for the revoked control connection to disappear before probing
	// a *new* TLS handshake. Never retry a business request on disconnect.
	until := time.Now().Add(3 * time.Second)
	for a.ok(t, "hosts")["items"].([]any)[0].(obj)["online"] != false {
		if time.Now().After(until) {
			t.Fatal("revoked session still online")
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.want(t, "ERR_AUTH_FAILED", "status", "--target", "bench-b")
	status(c)
	b.ok(t, "serve", "--off")
	a.ok(t, "forget", "--name", "bench-b")
	if len(a.ok(t, "hosts")["items"].([]any)) != 0 {
		t.Fatal("stale cache")
	}
	stopA()
	stopB()
	if conn, e := net.DialTimeout("tcp", addr, 100*time.Millisecond); e == nil {
		conn.Close()
		t.Fatal("residual listener")
	}
	t.Log("loopback listener closed")
}

func mcpProcess(t *testing.T, bin, dir string, argv []string, source, dest string, tail obj, id string, destination int) {
	t.Helper()
	ctx, end := context.WithTimeout(t.Context(), 70*time.Second)
	defer end()
	daemon := exec.CommandContext(ctx, bin, "daemon", "--instance-dir", dir)
	if e := daemon.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { daemon.Process.Kill(); daemon.Wait() }()
	time.Sleep(550 * time.Millisecond)
	state, _ := os.ReadFile(filepath.Join(dir, "stop"))
	t.Log("daemon marker", string(state))
	info, e := exec.CommandContext(ctx, bin, "inspect", "--instance-dir", dir, "--json").Output()
	t.Log("production inspect", string(info), e)
	cmd := exec.CommandContext(ctx, bin, "mcp", "--instance-dir", dir)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	var diag bytes.Buffer
	cmd.Stderr = &diag
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() {
		in.Close()
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	read := json.NewDecoder(out)
	send := json.NewEncoder(in)
	seq := 0
	request := func(method string, params obj) obj {
		seq++
		if e := send.Encode(obj{"jsonrpc": "2.0", "id": seq, "method": method, "params": params}); e != nil {
			t.Fatal(e)
		}
		var r obj
		if e := read.Decode(&r); e != nil || r["id"] != float64(seq) || r["error"] != nil {
			t.Fatal("MCP protocol", method, e)
		}
		return r["result"].(obj)
	}
	res := request("initialize", obj{"protocolVersion": "2025-11-25", "clientInfo": obj{"name": "bench", "version": "1"}, "capabilities": obj{}})
	if res["protocolVersion"] != "2025-11-25" {
		t.Fatal("date")
	}
	send.Encode(obj{"jsonrpc": "2.0", "method": "notifications/initialized", "params": obj{}})
	catalog := request("tools/list", obj{})["tools"].([]any)
	names := []string{"host_list", "host_status", "host_doctor", "request_status", "exec_run", "sync_delta", "log_tail", "process_manage", "pty_manage", "tunnel_manage", "ui_windows", "ui_snapshot", "ui_ocr", "ui_act", "ui_capture"}
	for i, tool := range catalog {
		if i >= len(names) || tool.(obj)["name"] != names[i] {
			t.Fatal("tool mismatch", i)
		}
	}
	if len(catalog) != len(names) {
		t.Fatal("tools")
	}
	t.Log("real stdio process initialize, initialized, tools/list=15")
	for _, x := range []struct {
		name, host string
		payload    obj
	}{
		{"host_list", "", nil}, {"host_status", "local", obj{}}, {"host_status", "bench-b", obj{}}, {"host_doctor", "bench-b", obj{}}, {"exec_run", "bench-b", obj{"argv": argv}}, {"request_status", "bench-b", obj{"request_id": id}}, {"sync_delta", "bench-b", obj{"source": source, "root": dest, "dry_run": false}}, {"log_tail", "bench-b", tail},
	} {
		args := obj{}
		if x.payload != nil {
			args = obj{"host": x.host, "payload": x.payload}
		}
		r := request("tools/call", obj{"name": x.name, "arguments": args})
		if r["isError"] != false {
			t.Fatal("MCP", x.name, r["structuredContent"].(obj)["error"])
		}
		t.Log("MCP", x.name, x.host, "OK")
	}
	manage := func(name, op string, payload obj) obj {
		r := request("tools/call", obj{"name": name + "_manage", "arguments": obj{"host": "bench-b", "op": op, "payload": payload}})
		envelope := r["structuredContent"].(obj)
		if r["isError"] != false {
			t.Fatal(name, op, envelope["error"])
		}
		t.Log("MCP", name+"_manage", op, "OK")
		return envelope["result"].(obj)
	}
	native := func(mode string) []string { return []string{argv[0], "-test.run=^TestNativeChild$", "--", mode} }
	job := manage("process", "launch", obj{"argv": native("wait")})
	if len(manage("process", "list", obj{})["items"].([]any)) != 1 {
		t.Fatal("MCP job")
	}
	manage("process", "kill", obj{"process_id": job["process_id"]})
	term := manage("pty", "open", obj{"argv": native("console"), "rows": 24, "cols": 80})
	manage("pty", "close", obj{"pty_id": term["pty_id"]})
	port := freePort(t)
	manage("tunnel", "open", tunnelPayload(port, destination))
	if len(manage("tunnel", "list", obj{})["items"].([]any)) != 1 {
		t.Fatal("MCP lease")
	}
	in.Close()
	if e := cmd.Wait(); e != nil || diag.Len() != 0 {
		t.Fatal("MCP shutdown", e)
	}
	assertReleased(t, port)
	t.Log("MCP process reaped, stderr empty, EOF released tunnel")
}

func (h *bench) follow(t *testing.T, payload obj) func() {
	ctx, end := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(end)
	r, w := io.Pipe()
	t.Cleanup(func() { r.Close() })
	done := make(chan int, 1)
	go func() {
		rc := app.Execute(ctx, h, []string{"log", "tail", "--instance-dir", h.dir, "--target", "bench-b", "--params", encode(payload), "--json", "--follow"}, os.Stdin, w, io.Discard)
		w.Close()
		done <- rc
	}()
	dec := json.NewDecoder(r)
	var first obj
	if dec.Decode(&first) != nil || first["event"] != "line" {
		t.Fatal("follow was not active", first)
	}
	return func() {
		timer := time.AfterFunc(3*time.Second, func() { r.Close() })
		defer timer.Stop()
		var terminal obj
		if dec.Decode(&terminal) != nil || terminal["ok"] != false {
			t.Fatal("old follow did not terminate")
		}
		if rc := <-done; rc == 0 || rc == 40 {
			t.Fatal("missed revocation", rc)
		}
		t.Log("in-flight follow terminated", terminal["error"].(obj)["message"])
	}
}
func TestRuntimeShortTemp(t *testing.T) {
	// Go 1.27 also uses GOTMPDIR for t.TempDir. Exercise the user's
	// actual temporary volume independently of the test binary's location.
	t.Setenv("GOTMPDIR", os.TempDir())
	root := fixtureRoot(t)
	p, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		t.Fatal(err)
	}
	var buf [32768]uint16
	n, err := syscall.GetShortPathName(p, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		t.Fatal("short path", n, err)
	}
	short := syscall.UTF16ToString(buf[:n])
	t.Setenv("GOTMPDIR", short)
	t.Run("canonical", func(t *testing.T) {
		h := &bench{dir: filepath.Join(fixtureRoot(t), "clean")}
		h.start(t)
	})
	t.Run("alias", func(t *testing.T) {
		if strings.EqualFold(short, root) {
			t.Skip("volume has no distinct 8.3 alias")
		}
		h := &bench{dir: filepath.Join(short, "alias")}
		h.launch(t)
		r := h.ok(t, "inspect")
		if r["enabled"] != false || r["paused"] != true || r["policy_valid"] != true || r["residual_count"] != float64(1) {
			t.Fatal("unverified private root did not latch", r)
		}
		h.want(t, "ERR_REMOTE_PAUSED", "resume")
	})
}

func TestRuntimeRepair(t *testing.T) {
	h := &bench{dir: filepath.Join(fixtureRoot(t), "repair")}
	stop := h.start(t)
	path := filepath.Join(h.dir, "policy.yaml")
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, []byte("version: bad\n"), 0600); e != nil {
		t.Fatal(e)
	}
	h.want(t, "ERR_INVALID_PARAMS", "policy", "apply")
	r := h.ok(t, "inspect")
	if r["paused"] != true || r["policy_valid"] != false {
		t.Fatal("repair mode")
	}
	h.want(t, "ERR_REMOTE_PAUSED", "identity")
	h.want(t, "ERR_REMOTE_PAUSED", "resume")
	h.ok(t, "pause")
	if e = os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	h.ok(t, "policy", "check")
	h.ok(t, "policy", "apply")
	if h.ok(t, "inspect")["paused"] != true {
		t.Fatal("repair released latch")
	}
	h.ok(t, "resume")
	if e = os.WriteFile(filepath.Join(h.dir, "audit", ".audit-tip"), []byte("corrupt"), 0600); e != nil {
		t.Fatal(e)
	}
	h.want(t, "ERR_AUDIT", "status")
	h.ok(t, "pause")
	if h.ok(t, "inspect")["audit_ready"] != false {
		t.Fatal("audit failure hidden")
	}
	stop()
}
