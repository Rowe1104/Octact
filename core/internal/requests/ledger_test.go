package requests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/protocol"
)

// Clone on write to simulate atomic commit, rollback and reopen in tests only.
type memory struct {
	mu   sync.Mutex
	rows map[Key]Record
	fail bool
}

func (m *memory) Update(ctx context.Context, edit func(map[Key]Record) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := maps.Clone(m.rows)
	if rows == nil {
		rows = make(map[Key]Record)
	}
	if err := edit(rows); err != nil {
		return err
	}
	if m.fail {
		return errors.New("private store diagnostic")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.rows = rows
	return nil
}

const (
	uuid    = "0194b1e8-8f2a-7d3c-9c12-4a2b3c4d5e6f"
	query   = `{"jsonrpc":"2.0","id":"q","method":"node.request_status","params":{"payload":{"request_id":"` + uuid + `"},"timeout_ms":10}}`
	success = `{"jsonrpc":"2.0","id":"a","result":{"exit_code":0,"stdout":"private output","stderr":"","truncated":false}}`
)

func request(method, payload string) string {
	return `{"jsonrpc":"2.0","id":"a","method":"` + method + `","params":{"request_id":"` + uuid + `","timeout_ms":10,"payload":` + payload + `}}`
}

var write = request("exec.run", `{"argv":["private argument"]}`)
var alice = Subject{"local:test", 1}

type fixture struct {
	*Ledger
	db     memory
	now    time.Time
	denied string
}

func setup(t *testing.T) *fixture {
	f := &fixture{now: time.Unix(1000, 0)}
	f.reopen(t)
	return f
}
func (f *fixture) reopen(t *testing.T) {
	t.Helper()
	l, err := Open(t.Context(), &f.db, func() time.Time { return f.now }, func(_ context.Context, s Subject, method, id string) error {
		if s.Identity == "" || id != uuid || method == f.denied {
			return protocol.Code("ERR_AUTH_REVOKED")
		}
		return nil
	}, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	f.Ledger = l
}
func (f *fixture) begin(t *testing.T, req string, want error) *Ticket {
	t.Helper()
	ticket, reply, err := f.Begin(t.Context(), alice, []byte(req))
	if err != want || reply != nil || (ticket != nil) != (want == nil) {
		t.Fatalf("unexpected reservation: %v", err)
	}
	return ticket
}
func (f *fixture) status(t *testing.T, s Subject, state string) protocol.Object {
	t.Helper()
	b, err := f.Status(t.Context(), s, []byte(query))
	if err != nil {
		t.Fatal(err)
	}
	call, err := protocol.Bind([]byte(query))
	if err != nil {
		t.Fatal(err)
	}
	obj, err := call.DecodeResponse(b)
	if err != nil {
		t.Fatal(err)
	}
	result := obj["result"].(protocol.Object)
	if result["state"] != state || state == "unknown" && len(result) != 1 || state != "unknown" && result["method"] != "exec.run" {
		t.Fatalf("unexpected state %v", result["state"])
	}
	return result
}

func TestConcurrentBegin(t *testing.T) {
	f := setup(t)
	var claims atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 64 {
		wg.Go(func() {
			<-start
			ticket, reply, err := f.Begin(t.Context(), alice, []byte(write))
			if ticket != nil && err == nil && reply == nil {
				claims.Add(1)
				return
			}
			if err != busy || ticket != nil || reply != nil {
				t.Errorf("duplicate: %v", err)
			}
		})
	}
	close(start)
	wg.Wait()
	if claims.Load() != 1 {
		t.Fatal(claims.Load())
	}
	f.status(t, alice, "running")
	f.begin(t, strings.Replace(write, "argument", "other", 1), conflict)
	f.begin(t, request("process.kill", `{"process_id":"a"}`), conflict)
	f.begin(t, query, protocol.ErrMethod)
}

func TestReplayAndPermissions(t *testing.T) {
	for state, response := range map[string]string{
		"succeeded": success,
		"failed":    `{"jsonrpc":"2.0","id":"a","error":{"code":-32023,"message":"private output","data":{"error_code":"ERR_IO","retryable":false}}}`,
		"cancelled": `{"jsonrpc":"2.0","id":"a","error":{"code":-32025,"message":"private output","data":{"error_code":"ERR_CANCELLED","retryable":false,"request_id":"` + uuid + `"}}}`,
	} {
		t.Run(state, func(t *testing.T) {
			f := setup(t)
			ticket := f.begin(t, write, nil)
			if err := ticket.Finish(t.Context(), []byte(response)); err != nil {
				t.Fatal(err)
			}
			if err := ticket.Finish(t.Context(), nil); err != conflict {
				t.Fatal(err)
			}
			if strings.Contains(fmt.Sprint(f.db.rows), "private") {
				t.Fatal("plaintext persisted")
			}
			f.reopen(t)
			got := f.status(t, alice, state)
			f.begin(t, strings.Replace(write, "argument", "other", 1), conflict)
			req := strings.NewReplacer(`"a"`, `"b"`, `"timeout_ms":10`, `"timeout_ms":30`).Replace(write)
			dup, b, err := f.Begin(t.Context(), alice, []byte(req))
			if dup != nil || err != nil {
				t.Fatal(err)
			}
			call, err := protocol.Bind([]byte(req))
			if err != nil {
				t.Fatal(err)
			}
			replay, err := call.DecodeResponse(b)
			if err != nil {
				t.Fatal(err)
			}
			field := "error"
			if state == "succeeded" {
				field = "result"
			}
			if got[field] == nil || fmt.Sprint(replay[field]) != fmt.Sprint(got[field]) || !strings.Contains(string(b), "private output") {
				t.Fatal("reply mismatch")
			}
			for _, other := range []Subject{{"inbound:test", 1}, {alice.Identity, 2}} {
				f.status(t, other, "unknown")
				if next, _, err := f.Begin(t.Context(), other, []byte(write)); err != nil || next == nil {
					t.Fatal("not isolated")
				}
			}
			for _, method := range []string{statusMethod, "exec.run"} {
				f.denied = method
				if b, err := f.Status(t.Context(), alice, []byte(query)); err != protocol.Code("ERR_AUTH_REVOKED") || b != nil {
					t.Fatal("permission leak")
				}
			}
			f.begin(t, write, protocol.Code("ERR_AUTH_REVOKED"))
		})
	}
}

func TestRecovery(t *testing.T) {
	f := setup(t)
	f.db.fail = true
	f.begin(t, write, ioFailure)
	if len(f.db.rows) != 0 {
		t.Fatal("failed commit")
	}
	f.db.fail = false
	ticket := f.begin(t, write, nil)
	if err := ticket.Finish(t.Context(), []byte(`{"jsonrpc":"2.0","id":"a","result":{}}`)); err == nil {
		t.Fatal("invalid completion")
	}
	f.db.fail = true
	if err := ticket.Finish(t.Context(), []byte(success)); err != ioFailure {
		t.Fatal(err)
	}
	if b, err := f.Status(t.Context(), alice, []byte(query)); b != nil || err != ioFailure {
		t.Fatal("read failure")
	}
	if l, err := Open(t.Context(), &f.db, f.Ledger.now, f.check, make([]byte, 32)); l != nil || err != ioFailure {
		t.Fatal("recovery failure")
	}
	f.db.fail = false
	f.now = f.now.Add(time.Hour)
	f.status(t, alice, "running")
	f.begin(t, write, busy)
	f.reopen(t)
	f.status(t, alice, "indeterminate")
	f.begin(t, write, unavailable)
	f.now = f.now.Add(10 * time.Minute)
	f.status(t, alice, "unknown")
	fresh := f.begin(t, write, nil)
	if err := ticket.Finish(t.Context(), []byte(success)); err != conflict {
		t.Fatal("stale owner")
	}
	if err := fresh.Finish(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	f.status(t, alice, "indeterminate")
}

func TestCapacityAndExpiration(t *testing.T) {
	f := setup(t)
	ticket := f.begin(t, write, nil)
	for i := 1; i < 4096; i++ {
		f.db.rows[Key{Generation: uint64(i)}] = Record{State: "running"}
	}
	f.now = f.now.Add(time.Hour)
	f.begin(t, write, busy)
	other := strings.Replace(write, "0194", "0195", 1)
	f.check = func(context.Context, Subject, string, string) error { return nil }
	f.begin(t, other, busy)
	if err := ticket.Finish(t.Context(), []byte(success)); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(10*time.Minute - time.Nanosecond)
	f.status(t, alice, "succeeded")
	f.begin(t, other, busy)
	f.now = f.now.Add(time.Nanosecond)
	f.begin(t, other, nil)
	f.status(t, alice, "unknown")
	if len(f.db.rows) != 4096 {
		t.Fatal("evicted live request")
	}
}

func TestStreamAndCanonicalPayload(t *testing.T) {
	f := setup(t)
	stream := strings.Repeat("A", 43)
	zeros := strings.Repeat("0", 64)
	payload := `{"root":"x","stream":"` + stream + `","changes":[],"revision":"` + zeros + `","bytes":0,"sha256":"` + zeros + `"}`
	raw := request("sync.apply", payload)
	f.begin(t, raw, nil)
	f.begin(t, strings.Replace(raw, `"bytes":0`, `"bytes":-0.0e1`, 1), busy)
	f.begin(t, strings.Replace(raw, stream, "B"+stream[1:], 1), conflict)
	obj := protocol.Object{"\ue000": nil, "😀": []any{json.Number("1.00"), json.Number("1e-7"), false, true}, "a": "<&>\u2028\n\x00\"\\"}
	want := "{\"a\":\"<&>\u2028\\n\\u0000\\\"\\\\\",\"😀\":[1,1e-7,false,true],\"\ue000\":null}"
	if string(canonical(nil, obj)) != want {
		t.Fatal("JCS mismatch")
	}
}

func TestFailClosed(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	if l, err := Open(ctx, nil, f.Ledger.now, f.check, make([]byte, 32)); l != nil || err != unavailable {
		t.Fatal("missing store")
	}
	if _, err := f.Status(ctx, Subject{}, []byte(query)); err != unavailable {
		t.Fatal("unauthenticated status")
	}
	if _, err := f.Status(ctx, alice, []byte(write)); err != protocol.ErrMethod {
		t.Fatal("wrong method")
	}
	ticket := f.begin(t, write, nil)
	if err := ticket.Finish(ctx, []byte(success)); err != nil {
		t.Fatal(err)
	}
	k := keyFor(alice, uuid)
	r := f.db.rows[k]
	r.Sealed += "x"
	f.db.rows[k] = r
	f.begin(t, write, ioFailure)
	if b, err := f.Status(ctx, alice, []byte(query)); b != nil || err != ioFailure {
		t.Fatal("accepted damaged response")
	}
	f.check = func(context.Context, Subject, string, string) error { return errors.New("private diagnostic") }
	f.begin(t, write, unavailable)
}
