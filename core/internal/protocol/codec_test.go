package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

const cancel = `{"jsonrpc":"2.0","method":"octact.cancel","params":{"id":"a"}}`
const tokenA = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
const uuid = "0194b1e8-8f2a-7d3c-9c12-4a2b3c4d5e6f"

func TestStrictJSON(t *testing.T) {
	for _, s := range []string{
		"", cancel + "{}", cancel + "x", cancel[:len(cancel)-1], "\ufeff" + cancel, "[" + cancel + "]",
		strings.Replace(cancel, `"a"`, `"a","i\u0064":"a"`, 1),
		strings.Replace(cancel, `"2.0"`, `"2.0","jsonrpc":"2.0"`, 1),
		strings.Replace(cancel, "params", "Params", 1),
		strings.Replace(cancel, "2.0", "1.0", 1),
		strings.Replace(cancel, `"id":"a"`, `"id":""`, 1),
		strings.Replace(cancel, `"id":"a"`, `"id":1`, 1),
		strings.Replace(cancel, `"id":"a"`, `"id":"a","extra":null`, 1),
		strings.Replace(cancel, `"id":"a"`, "", 1),
	} {
		if _, err := Decode(Cancel, []byte(s)); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	for _, bad := range []string{"\xff", "\ufffd", `\uFFFD`, `\ud800`, `\udc01`, `\uD800abc`} {
		if _, err := DecodeLogLine([]byte(`{"line":"` + bad + `"}`)); !errors.Is(err, ErrEncoding) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	for _, bad := range []string{`{"x":1e309}`, `{"x":0e999999999}`, `{"x":NaN}`, `{"x":1e-99999}`, `{"x":Infinity}`} {
		if _, err := parse([]byte(bad), MaxControl); err == nil {
			t.Error(bad)
		}
	}
	for _, n := range []int{31, 32} {
		raw := `{"x":` + strings.Repeat("[", n) + strings.Repeat("]", n) + "}"
		if _, err := parse([]byte(raw), MaxControl); (err == nil) != (n == 31) {
			t.Error(n, err)
		}
	}
	padded := cancel + strings.Repeat(" ", MaxControl-len(cancel))
	if _, err := Decode(Cancel, []byte(padded)); err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(Cancel, []byte(padded+" ")); err != ErrLimit {
		t.Fatal(err)
	}
}

func TestText(t *testing.T) {
	value := "E:\\团队 folder\\\"test\"\n👋e\u0301 & <x> " + `\uD800`
	msg := request("exec.run", Object{"argv": []string{value, ""}})
	b, err := Encode(Request, msg)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := Decode(Request, b)
	if err != nil {
		t.Fatal(err)
	}
	if got := obj["params"].(Object)["payload"].(Object)["argv"].([]any)[0]; got != value {
		t.Fatal(got)
	}
	if s, err := DecodeLogLine([]byte(`{"line":"\ud83d\udc4b"}`)); s != "👋" || err != nil {
		t.Fatal(s, err)
	}
	for _, s := range []string{"\xff", "\ufffd"} {
		if _, err := EncodeLogLine(s); err != ErrEncoding {
			t.Fatal(err)
		}
	}
}

func request(method string, payload Object) Object {
	params := Object{"timeout_ms": 1, "payload": payload}
	switch method {
	case "exec.run", "sync.apply", "pty.write", "tunnel.open", "gui.act":
		params["request_id"] = uuid
	}
	return Object{"jsonrpc": "2.0", "id": "a", "method": method, "params": params}
}

func TestRequestValidation(t *testing.T) {
	cases := vectors(t)
	for _, bad := range []Object{
		request("exec.run", Object{"argv": []string{""}}),
		request("unknown", Object{}),
		request("node.doctor", Object{"endpoint": Object{"ip": "::ffff:8.8.8.8", "port": 443}}),
		request("node.doctor", Object{"endpoint": Object{"ip": "fe80::1%eth0", "port": 80}}),
		request("gui.wait", Object{"condition": "gone", "query": "e\u0301"}),
		request("gui.ocr", Object{"window": "x", "region": Object{"start": Object{"x": 1, "y": 0}, "end": Object{"x": 0, "y": 1}}}),
		request("gui.act", Object{"window": "x", "action": "hotkey", "key": "x", "modifiers": []string{"Ctrl", "Ctrl"}}),
		request("log.tail", Object{"path": "x", "lines": 1, "since": "2025-02-30T00:00:00.000Z"}),
	} {
		if _, err := Encode(Request, bad); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	for _, s := range []string{"0", "1.00000000000000000001", "300001", "null", `"1"`} {
		raw := bytes.Replace(cases["node.status"].Request, []byte("10000"), []byte(s), 1)
		if _, err := Decode(Request, raw); err != ErrParams {
			t.Errorf("%s: %v", s, err)
		}
	}
	good := request("node.doctor", Object{"endpoint": Object{"ip": "::ffff:100.64.1.2", "port": 443}})
	if _, err := Encode(Request, good); err != nil {
		t.Fatal(err)
	}
}

func TestResponseBinding(t *testing.T) {
	cases := vectors(t)
	call, err := Bind(cases["exec.run"].Request)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range [][]byte{
		cases["process.kill"].Response,
		bytes.Replace(cases["exec.run"].Response, []byte(`"id":"a"`), []byte(`"id":"b"`), 1),
		[]byte(`{"jsonrpc":"2.0","id":"a","error":{"code":-32700,"message":"x","data":{"error_code":"ERR_PARSE","retryable":true}}}`),
	} {
		if _, err := call.DecodeResponse(raw); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	data := Object{"error_code": "ERR_BUSY", "retryable": false, "request_id": uuid}
	msg := Object{"jsonrpc": "2.0", "id": "a", "error": Object{"code": -32021, "message": "忙", "data": data}}
	if _, err := call.EncodeResponse(msg); err != nil {
		t.Fatal(err)
	}
	data["request_id"] = strings.Replace(uuid, "0194", "0195", 1)
	if _, err := call.EncodeResponse(msg); err == nil {
		t.Error("wrong request_id")
	}
	msg["id"] = nil
	if _, err := Encode(Failure, msg); err != nil {
		t.Fatal(err)
	}
	if _, err := call.EncodeResponse(msg); err == nil {
		t.Error("null id cannot complete an outstanding call")
	}
}

func TestResultSemantics(t *testing.T) {
	cases := vectors(t)
	for _, tc := range []struct {
		method string
		result Object
	}{
		{"node.request_status", Object{"state": "running", "method": "pty.open", "result": Object{}}},
		{"node.request_status", Object{"state": "succeeded", "method": "exec.run", "result": Object{"ok": true}}},
		{"node.request_status", Object{"state": "failed", "method": "exec.run"}},
		{"node.doctor", Object{"disk_free_mib": 0, "proxy_set": false, "private_interfaces": 0, "process_count": 0, "tcp": "reachable"}},
		{"exec.run", Object{"exit_code": 0, "stdout": strings.Repeat("测", 175000), "stderr": "", "truncated": false}},
		{"pty.write", Object{"written_bytes": 2}},
		{"pty.read", Object{"text": "a", "eof": false, "next_offset": 0}},
		{"pty.read", Object{"text": "测", "eof": true, "next_offset": 3}},
		{"log.tail", Object{"lines": []string{strings.Repeat("中", 2800)}, "truncated": false}},
	} {
		call, err := Bind(cases[tc.method].Request)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := call.EncodeResponse(Object{"jsonrpc": "2.0", "id": "a", "result": tc.result}); err == nil {
			t.Error(tc.method)
		}
	}
}

func TestNegotiation(t *testing.T) {
	hello := Object{"protocol_version": Version, "node_id": tokenA, "os": "linux", "arch": "arm64", "methods": []string{"exec.run", "node.status"}}
	raw, err := Encode(Hello, hello)
	if err != nil {
		t.Fatal(err)
	}
	common, err := Negotiate(raw, tokenA, Capabilities())
	if err != nil || len(common) != 0 || len(Capabilities()) != 0 {
		t.Fatal(common, err)
	}
	common, err = Negotiate(raw, tokenA, []string{"node.status", "pair.complete"})
	if err != nil || !reflect.DeepEqual(common, []string{"node.status"}) {
		t.Fatal(common, err)
	}
	if _, err := Negotiate(raw, "other", nil); err == nil {
		t.Fatal("identity mismatch")
	}
	hello["protocol_version"] = "1.1"
	if _, err := Encode(Hello, hello); err != ErrVersion {
		t.Error(err)
	}
	hello["protocol_version"] = Version
	for _, methods := range [][]string{{"pair.complete"}, {"node.status", "node.status"}, {"bogus"}} {
		hello["methods"] = methods
		if _, err := Encode(Hello, hello); err == nil {
			t.Error(methods)
		}
	}
}

func TestAttachAndSync(t *testing.T) {
	cases := vectors(t)
	call, err := Bind(cases["sync.apply"].Request)
	if err != nil {
		t.Fatal(err)
	}
	msg := Object{"protocol_version": Version, "id": "a", "stream": tokenA, "kind": "sync"}
	raw, err := Encode(Attach, msg)
	if err != nil || call.CheckAttach(raw, "") != nil {
		t.Fatal(err)
	}
	for key, value := range (Object{"stream": "B" + tokenA[1:], "kind": "log", "id": "b", "protocol_version": "2.0"}) {
		old := msg[key]
		msg[key] = value
		bad, _ := json.Marshal(msg)
		if call.CheckAttach(bad, "") == nil {
			t.Error(key)
		}
		msg[key] = old
	}
	msg["stream"] = tokenA[:42] + "B"
	if _, err := Encode(Attach, msg); err == nil {
		t.Error("noncanonical token")
	}
	obj, err := Decode(Request, cases["sync.apply"].Request)
	if err != nil {
		t.Fatal(err)
	}
	p := obj["params"].(Object)["payload"].(Object)
	for _, paths := range [][]string{{"a", "a"}, {"b", "a"}, {"../x"}, {"/x"}, {"a\\b"}} {
		var changes []Object
		for _, s := range paths {
			changes = append(changes, Object{"kind": "dir", "path": s})
		}
		p["changes"] = changes
		if _, err := Encode(Request, obj); err == nil {
			t.Error(paths)
		}
	}
	p["changes"] = []Object{{"kind": "dir", "path": "a"}}
	p["bytes"] = 1
	if _, err := Encode(Request, obj); err == nil {
		t.Error("wrong total")
	}
}

func FuzzControl(f *testing.F) {
	f.Add([]byte(cancel))
	f.Add([]byte(`{"jsonrpc":"2.0","method":"node.status","id":"a","params":{"timeout_ms":1,"payload":{}}}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		for _, k := range []Kind{Request, Hello, Cancel, Attach, Failure} {
			if obj, err := Decode(k, raw); err == nil {
				b, err := Encode(k, obj)
				if err == ErrLimit {
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				again, err := Decode(k, b)
				if err != nil || !reflect.DeepEqual(obj, again) {
					t.Fatal(err)
				}
			}
		}
	})
}
