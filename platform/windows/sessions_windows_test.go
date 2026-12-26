package main

import (
	"bytes"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"octact/core/ports"
)

// Only fixed test entry points are accepted. The production launcher never
// delegates to these fixtures or starts an unisolated job.
func (h *bench) Start(c ports.ManagedCommand) (ports.Process, error) {
	if !slices.Equal(c.Argv, nativeArgs(h.exe, "wait")) {
		return nil, ports.ErrProgram
	}
	return startJob(c, 0, false)
}
func (h *bench) OpenTerminal(c ports.ManagedCommand, s ports.Size) (ports.Terminal, error) {
	if !slices.Equal(c.Argv, nativeArgs(h.exe, "console")) && !slices.Equal(c.Argv, nativeArgs(h.exe, "volume")) {
		return nil, ports.ErrProgram
	}
	return startConsole(c, s, false)
}
func nativeArgs(exe, mode string) []string {
	return []string{exe, "-test.run=^TestNativeChild$", "--", mode}
}
func (a *bench) remote(t *testing.T, method string, payload obj) obj {
	t.Helper()
	group, op, _ := strings.Cut(method, ".")
	return a.ok(t, group, op, "--target", "bench-b", "--params", encode(payload))
}
func (a *bench) managedTest(t *testing.T, dest, exe string) {
	job := a.remote(t, "process.launch", obj{"argv": nativeArgs(exe, "wait")})
	rows := a.remote(t, "process.list", obj{})["items"].([]any)
	if len(rows) != 1 || rows[0].(obj)["owned"] != true || rows[0].(obj)["pid"] != job["pid"] {
		t.Fatal("owner")
	}
	t.Log("test authorization for owned job", job["pid"])
	a.remote(t, "process.kill", obj{"process_id": job["process_id"]})
	if len(a.remote(t, "process.list", obj{})["items"].([]any)) != 0 {
		t.Fatal("job still listed")
	}
	a.remote(t, "sync.manifest", obj{"root": dest})
}
func (a *bench) terminalTest(t *testing.T) {
	open := func(mode string) any {
		return a.remote(t, "pty.open", obj{"argv": nativeArgs(a.exe, mode), "rows": 24, "cols": 80})["pty_id"]
	}
	id := open("console")
	a.remote(t, "pty.resize", obj{"pty_id": id, "rows": 30, "cols": 100})
	var output string
	offset := 0
	readUntil := func(want string) {
		for i := 0; i < 32; i++ {
			r := a.remote(t, "pty.read", obj{"pty_id": id, "offset": offset, "max_bytes": 16384})
			text := r["text"].(string)
			output += text
			offset += len(text)
			if r["next_offset"] != float64(offset) {
				t.Fatal("offset")
			}
			if strings.Contains(output, want) {
				return
			}
			if r["eof"] == true {
				break
			}
		}
		t.Fatal("missing console response", output)
	}
	readUntil("终端就绪")
	a.remote(t, "pty.write", obj{"pty_id": id, "text": "中文\r"})
	readUntil("收到中文")
	a.remote(t, "pty.close", obj{"pty_id": id})
	id = open("volume")
	until := time.Now().Add(15 * time.Second)
	for {
		rc, r := a.run(t.Context(), "pty", "read", "--target", "bench-b", "--params", encode(obj{"pty_id": id, "offset": 0, "max_bytes": 512}))
		if rc == 50 && r["error"].(obj)["message"] == "ERR_LIMIT" {
			break
		}
		if rc != 0 || time.Now().After(until) {
			t.Fatal("ring cursor", rc)
		}
		time.Sleep(80 * time.Millisecond)
	}
	a.remote(t, "pty.close", obj{"pty_id": id})
	t.Log("ConPTY UTF-8 Chinese input/output and expired cursor after >1 MiB")
}
func tunnelPayload(port, destination int) obj {
	return obj{"local_port": port, "destination": obj{"ip": "127.0.0.1", "port": destination}}
}
func loop(port int) string { return "127.0.0.1:" + strconv.Itoa(port) }
func assertReleased(t *testing.T, port int) {
	t.Helper()
	start := time.Now()
	for time.Since(start) < 3*time.Second {
		l, e := net.Listen("tcp4", loop(port))
		if e == nil {
			l.Close()
			t.Log("released port", port, time.Since(start))
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("listener retained", port)
}
func (a *bench) openTunnel(t *testing.T, dest int) func() {
	port := freePort(t)
	a.remote(t, "tunnel.open", tunnelPayload(port, dest))
	return func() { assertReleased(t, port) }
}
func (a *bench) tunnelTest(t *testing.T, ln *net.TCPListener, dest int) {
	port := freePort(t)
	id := a.remote(t, "tunnel.open", tunnelPayload(port, dest))["tunnel_id"]
	if len(a.remote(t, "tunnel.list", obj{})["items"].([]any)) != 1 {
		t.Fatal("tunnel")
	}
	if l, e := net.Listen("tcp4", loop(port)); e == nil {
		l.Close()
		t.Fatal("reused port")
	}
	for i := 0; i < 2; i++ {
		c, e := net.DialTimeout("tcp4", loop(port), time.Second)
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
		deadline := time.Now().Add(6 * time.Second)
		c.SetDeadline(deadline)
		ln.SetDeadline(deadline)
		other, e := ln.AcceptTCP()
		if e != nil {
			t.Fatal(e)
		}
		defer other.Close()
		other.SetDeadline(deadline)
		x, y := c.(*net.TCPConn), other
		if i == 1 {
			x, y = y, x
		}
		send := func(from, to *net.TCPConn, s string) {
			if _, e := io.WriteString(from, s); e != nil {
				t.Fatal(e)
			}
			if e := from.CloseWrite(); e != nil {
				t.Fatal(e)
			}
			b, e := io.ReadAll(to)
			if e != nil || string(b) != s {
				t.Fatal("half close", len(b), e)
			}
		}
		send(x, y, "中文")
		send(y, x, "reply")
	}
	a.remote(t, "tunnel.close", obj{"tunnel_id": id})
	t.Log("exclusive loopback, two Yamux streams, both TCP half-close orders")
}
func (b *bench) auditTest(t *testing.T, a *bench, dest, fp string) {
	file := filepath.Join(dest, "export.jsonl")
	args := []string{"audit", "search", "--from", "2020-01-01T00:00:00Z", "--to", "2099-01-01T00:00:00Z", "--direction", "inbound"}
	// The optional production MCP exercise may be absent. Generate enough
	// real admission/completion pairs for pagination in either configuration.
	first := b.ok(t, args...)
	for n := len(first["items"].([]any)); n <= 100; n += 2 {
		a.ok(t, "status", "--target", "bench-b")
	}
	b.want(t, "ERR_PATH_PROTECTED", append(args, "--export", file+".db")...)
	result := b.ok(t, append(args, "--export", file)...)
	data, e := os.ReadFile(file)
	if e != nil || len(result["items"].([]any)) == 0 || bytes.Contains(data, []byte(fp)) || bytes.Contains(data, []byte("octact://")) || bytes.Contains(data, []byte("中文")) {
		t.Fatal("export", e)
	}
	cursor := result["next_cursor"].(string)
	if len(result["items"].([]any)) != 100 || cursor == "" {
		t.Fatal("missing next page")
	}
	total := 100
	for token := cursor; token != ""; {
		next := b.ok(t, append(args, "--cursor", token)...)
		count := len(next["items"].([]any))
		if count < 1 || count > 100 || total > len(data) {
			t.Fatal("pagination stalled")
		}
		total += count
		token = next["next_cursor"].(string)
	}
	if total != bytes.Count(data, []byte("\n")) {
		t.Fatal("export count")
	}
	b.want(t, "ERR_REQUEST_CONFLICT", append(args, "--cursor", cursor+"x")...)
	b.want(t, "ERR_REQUEST_CONFLICT", append(args, "--cursor", cursor, "--method", "node.status")...)
	t.Log("admin.audit verified anonymous JSONL rows", bytes.Count(data, []byte("\n")))
}
