package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/protocol"
)

const uuid = "0194b1e8-8f2a-7d3c-9c12-4a2b3c4d5e6f"

type stub struct {
	call   func(context.Context, protocol.Invocation) (protocol.Reply, error)
	delta  func(protocol.Delta) (protocol.Reply, error)
	closed atomic.Int32
}

func (b *stub) Close() error { b.closed.Add(1); return nil }
func (b *stub) Hosts(context.Context) ([]protocol.HostInfo, error) {
	return []protocol.HostInfo{{Alias: "lab"}}, nil
}
func (b *stub) Call(ctx context.Context, r protocol.Invocation) (protocol.Reply, error) {
	if b.call == nil {
		return protocol.Reply{}, protocol.ErrInternal
	}
	return b.call(ctx, r)
}
func (b *stub) SyncApply(_ context.Context, r protocol.Delta) (protocol.Reply, error) {
	if b.delta == nil {
		return protocol.Reply{}, protocol.ErrInternal
	}
	return b.delta(r)
}

type pipe struct {
	t       *testing.T
	in      *io.PipeWriter
	out     *bufio.Reader
	done    chan error
	backend *stub
}

func start(t *testing.T, b *stub) *pipe {
	t.Helper()
	in, write := io.Pipe()
	read, out := io.Pipe()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	p := &pipe{t, write, bufio.NewReader(read), make(chan error, 1), b}
	go func() {
		p.done <- Serve(ctx, in, out, "test-build", b)
		_ = out.Close()
	}()
	t.Cleanup(func() { cancel(); _ = read.Close(); _ = write.Close() })
	return p
}
func (p *pipe) send(line string) {
	p.t.Helper()
	if _, err := io.WriteString(p.in, line+"\n"); err != nil {
		p.t.Fatal(err)
	}
}
func (p *pipe) read() object {
	p.t.Helper()
	line, err := p.out.ReadBytes('\n')
	if err != nil {
		p.t.Fatal(err)
	}
	o, err := protocol.ParseStrictJSON(line, maxOutput+1)
	if err != nil || o["jsonrpc"] != "2.0" || len(o) != 3 {
		p.t.Fatalf("non-RPC stdout, bytes=%d: %v", len(line), err)
	}
	return o
}
func (p *pipe) request(id any, method string, params object) {
	p.t.Helper()
	req := object{"jsonrpc": "2.0", "method": method}
	if id != nil {
		req["id"] = id
	}
	if params != nil {
		req["params"] = params
	}
	raw, err := json.Marshal(req)
	if err != nil {
		p.t.Fatal(err)
	}
	p.send(string(raw))
}
func (p *pipe) rpc(id any, method string, params object) object {
	p.t.Helper()
	p.request(id, method, params)
	r := p.read()
	if fmt.Sprint(r["id"]) != fmt.Sprint(id) {
		p.t.Fatalf("wrong id %v", r)
	}
	return r
}
func (p *pipe) finish() {
	p.t.Helper()
	if err := p.in.Close(); err != nil {
		p.t.Fatal(err)
	}
	if _, err := p.out.ReadByte(); err != io.EOF {
		p.t.Fatal("unexpected trailing stdout", err)
	}
	if err := <-p.done; err != nil || p.backend.closed.Load() != 1 {
		p.t.Fatal("session cleanup", err)
	}
}
func (p *pipe) init() {
	p.t.Helper()
	r := p.rpc(100, "initialize", object{"protocolVersion": "2025-03-26", "capabilities": object{}, "clientInfo": object{"name": "test", "version": "1"}})["result"].(object)
	if r["protocolVersion"] != "2025-11-25" || r["serverInfo"].(object)["version"] != "test-build" || r["capabilities"].(object)["tools"].(object)["listChanged"] != false || !strings.Contains(r["instructions"].(string), "request_status") {
		p.t.Fatal(r)
	}
}
func (p *pipe) ready() { p.init(); p.request(nil, "notifications/initialized", nil) }
func rpcErr(t *testing.T, r object, code string) {
	t.Helper()
	if r["error"].(object)["code"] != json.Number(code) || r["result"] != nil {
		t.Fatal(r)
	}
}

func TestLifecycleAndFraming(t *testing.T) {
	p := start(t, &stub{})
	p.request(nil, "notifications/initialized", nil)
	rpcErr(t, p.rpc(1, "tools/list", nil), "-32600")
	rpcErr(t, p.rpc(2, "initialize", object{}), "-32602")
	p.init()
	rpcErr(t, p.rpc(3, "tools/call", object{"name": "host_list"}), "-32600")
	rpcErr(t, p.rpc(4, "tools/list", nil), "-32600")
	p.request(nil, "notifications/initialized", nil)
	rpcErr(t, p.rpc(5, "initialize", nil), "-32600")
	rpcErr(t, p.rpc(6, "tools/call", object{"name": "pair"}), "-32602")
	rpcErr(t, p.rpc(7, "unrecognized", nil), "-32601")
	for _, raw := range []string{"{", string([]byte{0xff}), `{"jsonrpc":"2.0","id":1,"id":2,"method":"ping"}`, `{"method":"\ud800"}`} {
		p.send(raw)
		rpcErr(t, p.read(), "-32700")
	}
	for _, raw := range []string{"[]", `{"id":null,"method":"ping","jsonrpc":"2.0"}`, strings.Repeat("x", maxInput+1)} {
		p.send(raw)
		rpcErr(t, p.read(), "-32600")
	}
	ping := `{"jsonrpc":"2.0","method":"ping","id":9}`
	p.send(ping + strings.Repeat(" ", maxInput-len(ping)))
	if p.read()["result"] == nil {
		t.Fatal("boundary ping")
	}
	p.finish()
}

func (p *pipe) call(id int, name string, args object, wantError bool) object {
	p.t.Helper()
	r := p.rpc(id, "tools/call", object{"name": name, "arguments": args})["result"].(object)
	blocks := r["content"].([]any)
	text := blocks[0].(object)
	env := r["structuredContent"].(object)
	decoded, err := protocol.ParseStrictJSON([]byte(text["text"].(string)), maxOutput)
	if len(blocks) != 1 || text["type"] != "text" || r["isError"] != wantError || env["ok"] != !wantError || err != nil || !reflect.DeepEqual(decoded, env) {
		p.t.Fatalf("invalid dual result %v", r)
	}
	return env
}

func TestToolCatalogAndInvocations(t *testing.T) {
	file, err := os.ReadFile("../../../docs/architecture/v1.vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		Cases []struct {
			Method   string
			Response struct{ Result object }
		}
	}
	if err = json.Unmarshal(file, &vectors); err != nil {
		t.Fatal(err)
	}
	results := map[string]object{}
	for _, v := range vectors.Cases {
		results[v.Method] = v.Response.Result
	}
	var calls atomic.Int32
	b := &stub{call: func(_ context.Context, r protocol.Invocation) (protocol.Reply, error) {
		calls.Add(1)
		if r.Target != "lab" || r.TimeoutMS != 1234 {
			t.Error("route", r)
		}
		if r.Method == "exec.run" && !protocol.ValidUUIDv7(r.RequestID) {
			t.Error("missing UUIDv7")
		}
		if r.Method != "exec.run" && r.RequestID != "" {
			t.Error("read with id")
		}
		return protocol.Reply{Result: results[r.Method]}, nil
	}, delta: func(r protocol.Delta) (protocol.Reply, error) {
		calls.Add(1)
		if r.Source != "/src" || r.Root != "D:\\app" || r.Target != "lab" {
			t.Error(r)
		}
		if r.DryRun {
			if r.RequestID != "" {
				t.Error("dry-run with id")
			}
			return protocol.Reply{Result: object{"revision": strings.Repeat("f", 64), "changes": []any{}}}, nil
		}
		if !protocol.ValidUUIDv7(r.RequestID) {
			t.Error("missing write id")
		}
		return protocol.Reply{Result: results["sync.apply"]}, nil
	}}
	p := start(t, b)
	p.ready()
	got := p.rpc(1, "tools/list", nil)["result"].(object)["tools"].([]any)
	names := []string{"host_list", "host_status", "host_doctor", "request_status", "exec_run", "sync_delta", "log_tail", "process_manage", "pty_manage", "tunnel_manage", "ui_windows", "ui_snapshot", "ui_ocr", "ui_act", "ui_capture"}
	if len(got) != len(names) {
		t.Fatal(len(got))
	}
	defs, err := protocol.Definitions()
	if err != nil {
		t.Fatal(err)
	}
	payloads := []object{nil, {}, {}, {"request_id": uuid}, {"argv": []string{"whoami"}}, {"source": "/src", "root": "D:\\app", "dry_run": true}, {"path": "/log", "lines": 10}}
	for i, item := range got {
		name := names[i]
		spec := item.(object)
		schema := spec["inputSchema"].(object)
		raw, _ := json.Marshal(schema)
		if spec["name"] != name || schema["type"] != "object" || strings.Contains(string(raw), "$ref") {
			t.Fatal(spec)
		}
		if name == "ui_act" {
			branches := schema["oneOf"].([]any)
			if len(branches) != 2 {
				t.Fatal(schema)
			}
			for _, branch := range branches {
				if branch.(object)["additionalProperties"] != false {
					t.Fatal(branch)
				}
			}
		} else if schema["additionalProperties"] != false {
			t.Fatal(schema)
		}
		if name == "log_tail" {
			expected, _ := json.Marshal(defs["log_tailInput"])
			if string(expected) != string(raw) || strings.Contains(string(raw), "stream") {
				t.Fatal("log schema drift")
			}
		}
		if strings.HasPrefix(name, "ui_") {
			continue // TestGUIInputs exercises the GUI-specific payloads.
		}
		if strings.HasSuffix(name, "_manage") {
			if len(schema["oneOf"].([]any)) < 3 {
				t.Fatal(schema)
			}
			p.call(110+i, name, object{"payload": object{}}, true)
			p.call(120+i, name, object{"op": "list", "payload": object{}, "request_id": uuid}, true)
			continue
		}
		args := object{}
		if i != 0 {
			args = object{"host": "lab", "timeout_ms": 1234, "payload": payloads[i]}
		}
		env := p.call(i+10, name, args, false)
		if name == "exec_run" && !protocol.ValidUUIDv7(env["request_id"].(string)) {
			t.Fatal(env)
		}
		if name == "sync_delta" {
			if env["request_id"] != nil {
				t.Fatal(env)
			}
			payloads[i]["dry_run"] = false
			applied := p.call(20, name, args, false)
			if !protocol.ValidUUIDv7(applied["request_id"].(string)) {
				t.Fatal(applied)
			}
		}
		args["extra"] = true
		p.call(i+30, name, args, true)
		if i != 0 {
			delete(args, "extra")
			payloads[i]["stream"] = "forbidden"
			p.call(i+40, name, args, true)
		}
	}
	for i, args := range []object{
		{"payload": object{"source": "rel", "root": "/dst", "dry_run": false}},
		{"payload": object{"source": "/src", "root": "/dst"}},
		{"payload": object{"source": "/src", "root": "/dst", "dry_run": "true"}},
		{"payload": object{"source": "/src", "root": "/dst", "dry_run": true}, "request_id": uuid},
	} {
		p.call(50+i, "sync_delta", args, true)
	}
	for i, args := range []object{{}, {"host": "BAD", "payload": object{}}, {"timeout_ms": 0, "payload": object{}}, {"payload": object{}, "request_id": uuid}} {
		p.call(60+i, "host_status", args, true)
	}
	p.call(70, "log_tail", object{"stream": "bad", "payload": object{"path": "/log", "lines": 1}}, true)
	p.call(71, "host_doctor", object{"payload": object{"endpoint": object{"ip": "8.8.8.8", "port": 80}}}, true)
	p.finish()
	if calls.Load() != 7 {
		t.Fatal("unexpected dispatch", calls.Load())
	}
}

func TestToolFailures(t *testing.T) {
	p := start(t, &stub{call: func(ctx context.Context, r protocol.Invocation) (protocol.Reply, error) {
		if r.Target != "local" {
			t.Error(r.Target)
		}
		switch r.Method {
		case "exec.run":
			if r.RequestID != uuid {
				t.Error("id changed")
			}
			if r.TimeoutMS == 1 {
				<-ctx.Done()
				return protocol.Reply{}, ctx.Err()
			}
			return protocol.Reply{Result: object{"exit_code": 23, "stdout": "中文", "stderr": "", "truncated": false}}, nil
		default:
			return protocol.Reply{}, protocol.Code("ERR_SCOPE_DENIED")
		}
	}})
	p.ready()
	args := object{"request_id": uuid, "payload": object{"argv": []string{"test"}}}
	env := p.call(1, "exec_run", args, true)
	if env["result"].(object)["exit_code"] != json.Number("23") || env["request_id"] != uuid {
		t.Fatal(env)
	}
	args["timeout_ms"] = 1
	env = p.call(2, "exec_run", args, true)
	if env["request_id"] != uuid || env["error"].(object)["data"].(object)["error_code"] != "ERR_TIMEOUT" {
		t.Fatal(env)
	}
	env = p.call(3, "host_status", object{"payload": object{}}, true)
	if env["error"].(object)["data"].(object)["error_code"] != "ERR_SCOPE_DENIED" {
		t.Fatal(env)
	}
	p.finish()
}

func TestBoundedConcurrencyCancellationAndEOF(t *testing.T) {
	started, stopped := make(chan string, 9), make(chan string, 9)
	p := start(t, &stub{call: func(ctx context.Context, r protocol.Invocation) (protocol.Reply, error) {
		started <- r.Target
		<-ctx.Done()
		stopped <- r.Target
		return protocol.Reply{}, ctx.Err()
	}})
	p.ready()
	for i := range 8 {
		var id any = i
		if i == 0 {
			id = "1"
		}
		p.request(id, "tools/call", object{"name": "host_status", "arguments": object{"host": fmt.Sprintf("lab-%d", i), "payload": object{}}})
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("slot not available")
		}
	}
	p.request(1, "ping", nil)
	rpcErr(t, p.read(), "-32600")
	env := p.call(10, "host_status", object{"payload": object{}}, true)
	if env["error"].(object)["data"].(object)["error_code"] != "ERR_BUSY" {
		t.Fatal(env)
	}
	p.request(nil, "notifications/cancelled", object{"requestId": object{}})
	p.request(nil, "notifications/cancelled", object{"requestId": "unknown"})
	p.request(nil, "notifications/cancelled", object{"requestId": "1"})
	select {
	case name := <-stopped:
		if name != "lab-0" {
			t.Fatal("wrong call cancelled", name)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancel starved")
	}
	if p.rpc(11, "ping", nil)["result"] == nil {
		t.Fatal("ping failed")
	}
	p.finish()
	if len(stopped) != 7 {
		t.Fatal("EOF did not cancel remaining calls", len(stopped))
	}
}

func TestOutputCap(t *testing.T) {
	var w strings.Builder
	s := server{out: &w}
	s.result("big", object{"field": strings.Repeat("x", maxOutput)})
	if w.Len() > maxOutput || !strings.HasSuffix(w.String(), "\n") {
		t.Fatal(w.Len())
	}
	r, err := protocol.ParseStrictJSON([]byte(w.String()), maxOutput)
	if err != nil {
		t.Fatal(err)
	}
	rpcErr(t, r, "-32603")
}

func FuzzMessage(f *testing.F) {
	f.Add(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	f.Add(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":[]}}`)
	f.Fuzz(func(t *testing.T, line string) {
		if len(line) > maxInput {
			return
		}
		s := server{out: io.Discard}
		s.receive(t.Context(), []byte(line))
	})
}

func TestManageDiscriminators(t *testing.T) {
	for _, tt := range []struct {
		name, op string
		payload  object
		write    bool
	}{
		{"process_manage", "list", object{}, false},
		{"process_manage", "launch", object{"argv": []any{"/tool"}}, true},
		{"process_manage", "kill", object{"process_id": "abc"}, true},
		{"pty_manage", "open", object{"argv": []any{"/tool"}, "rows": json.Number("24"), "cols": json.Number("80")}, true},
		{"pty_manage", "write", object{"pty_id": "a", "text": "text"}, true},
		{"pty_manage", "read", object{"pty_id": "a", "max_bytes": json.Number("4"), "offset": json.Number("0")}, false},
		{"pty_manage", "resize", object{"pty_id": "a", "rows": json.Number("24"), "cols": json.Number("80")}, true},
		{"pty_manage", "close", object{"pty_id": "a"}, true},
		{"tunnel_manage", "open", object{"local_port": json.Number("4201"), "destination": object{"ip": "127.0.0.1", "port": json.Number("4200")}}, true},
		{"tunnel_manage", "list", object{}, false},
		{"tunnel_manage", "close", object{"tunnel_id": "a"}, true},
	} {
		tool, ok := lookup(tt.name)
		if !ok {
			t.Fatal(tt.name)
		}
		args := object{"op": tt.op, "payload": tt.payload}
		r, e := tool.parse(args)
		if e != nil || r.Method != tool.method+"."+tt.op || protocol.ValidUUIDv7(r.RequestID) != tt.write {
			t.Fatal(tt.name, tt.op, e)
		}
		args["request_id"] = uuid
		if r, e = tool.parse(args); (e == nil) != tt.write || tt.write && r.RequestID != uuid {
			t.Fatal(tt.op, e)
		}
		args["request_id"] = "bad"
		if _, e = tool.parse(args); e == nil {
			t.Fatal("malformed write ID")
		}
		delete(args, "request_id")
		tt.payload["unknown"] = true
		if _, e = tool.parse(args); e == nil {
			t.Fatal("extra field")
		}
	}
}
