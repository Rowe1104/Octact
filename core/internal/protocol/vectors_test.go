package protocol

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const docs = "../../../docs/architecture/"

type vector struct {
	Method                                             string
	Request, Response, InvalidRequest, InvalidResponse json.RawMessage
}

func vectors(t *testing.T) map[string]vector {
	t.Helper()
	raw, err := os.ReadFile(docs + "v1.vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Cases []vector
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	cases := map[string]vector{}
	for _, v := range data.Cases {
		if _, dup := cases[v.Method]; dup {
			t.Fatal("duplicate method", v.Method)
		}
		cases[v.Method] = v
	}
	return cases
}

func mustContract(t *testing.T) *contract {
	t.Helper()
	c, err := loadContract()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func checkSchema(t *testing.T, key string, good, bad []byte) {
	t.Helper()
	schema := mustContract(t).defs[key]
	if schema == nil {
		t.Fatal("missing schema", key)
	}
	for i, b := range [][]byte{good, bad} {
		obj, err := parse(b, MaxControl)
		if err != nil {
			t.Fatalf("invalid fixture JSON %s: %v", key, err)
		}
		if (schema.Validate(obj) == nil) != (i == 0) {
			t.Fatalf("unexpected schema verdict %s #%d", key, i)
		}
	}
}

func roundTrip(t *testing.T, raw, bad []byte, decode func([]byte) (Object, error), encode func(Object) ([]byte, error)) {
	t.Helper()
	obj, err := decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	b, err := encode(obj)
	if err != nil {
		t.Fatal(err)
	}
	again, err := decode(b)
	if err != nil || !reflect.DeepEqual(obj, again) {
		t.Fatal("round trip changed message", err)
	}
	if _, err := decode(bad); err == nil {
		t.Fatal("decoded invalid fixture")
	}
	invalid, err := parse(bad, MaxControl)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := encode(invalid); err == nil {
		t.Fatal("encoded invalid fixture")
	}
}

func testKind(t *testing.T, k Kind, good, bad []byte) {
	t.Helper()
	roundTrip(t, good, bad, func(raw []byte) (Object, error) { return Decode(k, raw) }, func(obj Object) ([]byte, error) { return Encode(k, obj) })
}

func TestMethodVectors(t *testing.T) {
	c := mustContract(t)
	cases := vectors(t)
	if len(cases) != 25 || len(cases) != len(c.methods) {
		t.Fatal("incomplete v1 method coverage")
	}
	for method, key := range c.methods {
		t.Run(method, func(t *testing.T) {
			v := cases[method]
			checkSchema(t, "request", v.Request, v.InvalidRequest)
			checkSchema(t, key+"Request", v.Request, v.InvalidRequest)
			checkSchema(t, key+"Response", v.Response, v.InvalidResponse)
			testKind(t, Request, v.Request, v.InvalidRequest)
			call, err := Bind(v.Request)
			if err != nil || call.method != method {
				t.Fatal(method, err)
			}
			roundTrip(t, v.Response, v.InvalidResponse, call.DecodeResponse, call.EncodeResponse)
		})
	}
}

func TestOtherVectors(t *testing.T) {
	raw, err := os.ReadFile(docs + "v1.vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Other []struct {
			Key            string
			Valid, Invalid json.RawMessage
		}
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Other) < 14 {
		t.Fatal("missing other cases")
	}
	for _, v := range data.Other {
		t.Run(v.Key, func(t *testing.T) {
			checkSchema(t, v.Key, v.Valid, v.Invalid)
			switch k := Kind(v.Key); k {
			case Cancel, Attach, Hello, Failure:
				testKind(t, k, v.Valid, v.Invalid)
			case "gui_waitParams":
				wrap := func(raw []byte) []byte {
					return []byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":"a","method":"gui.wait","params":%s}`, raw))
				}
				testKind(t, Request, wrap(v.Valid), wrap(v.Invalid))
			default:
				if !strings.HasSuffix(v.Key, "Input") {
					t.Fatal("unhandled wire fixture", v.Key)
				}
			}
		})
	}
}

func TestErrors(t *testing.T) {
	text, err := os.ReadFile(docs + "interfaces.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := regexp.MustCompile(`(?m)^\| (-[0-9]+) \| (ERR_[A-Z_]+) \| ([0-9]+) \|`).FindAllStringSubmatch(string(text), -1)
	seen := map[Code]bool{}
	call, err := Bind(vectors(t)["node.status"].Request)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		code := Code(row[2])
		seen[code] = true
		n, ok := code.Number()
		exit, known := code.ExitStatus()
		if !ok || !known || strconv.Itoa(n) != row[1] || strconv.Itoa(exit) != row[3] {
			t.Fatalf("mapping for %v", row)
		}
		data := Object{"error_code": code, "retryable": false}
		failure := Object{"code": n, "message": "拒绝", "data": data}
		msg := Object{"id": "a", "jsonrpc": "2.0", "error": failure}
		if _, err := call.EncodeResponse(msg); err != nil {
			t.Fatal(code, err)
		}
		failure["code"] = n - 1
		if _, err := call.EncodeResponse(msg); err == nil {
			t.Fatal("wrong number for", code)
		}
	}
	if len(seen) != 40 || len(mustContract(t).codes) != len(seen) {
		t.Fatal("error table coverage", len(seen))
	}
	if _, ok := Code("ERR_UNKNOWN").ExitStatus(); ok {
		t.Fatal("unmapped error accepted")
	}
}
