// Package requests tracks v1 side effects. It has no provider
// or runtime wiring. A reservation alone never authorizes execution.
package requests

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"time"

	"octact/core/internal/protocol"
)

const (
	capacity                   = 4096
	retention                  = 10 * time.Minute
	statusMethod               = "node.request_status"
	busy         protocol.Code = "ERR_BUSY"
	conflict     protocol.Code = "ERR_REQUEST_CONFLICT"
	unavailable  protocol.Code = "ERR_UNAVAILABLE"
	ioFailure    protocol.Code = "ERR_IO"
)

// Subject is authenticated by the caller. Identity includes the authority
// namespace (local instance or inbound peer), never an alias or a wire field.
type Subject struct {
	Identity   string
	Generation uint64
}

// Check must verify current authority including generation and original
// permissions. If resource grants cannot be reconstructed it must deny.
// Return a v1 error code on denial.
type Check func(ctx context.Context, subject Subject, method, requestID string) error

type Key struct {
	SubjectHash [32]byte
	Generation  uint64
	RequestID   string
}

type rulesKey struct{}

// WithRules binds stored results to the executing side's resource policy.
// Changing rules must not free a used UUID for execution a second time.
func WithRules(ctx context.Context, digest [32]byte) context.Context {
	return context.WithValue(ctx, rulesKey{}, digest)
}
func rules(ctx context.Context) [32]byte { d, _ := ctx.Value(rulesKey{}).([32]byte); return d }

type Record struct {
	Rules         [32]byte
	Method, State string
	Digest        [32]byte
	Attempt       [16]byte
	Expires       time.Time
	Sealed        string // binary ciphertext, never UTF-8 transcoded
}

// Store must be exclusively owned across recovery, protect integrity and
// confidentiality, and serialize transactions over the entire bounded table.
// Update calls edit once, rolls back on callback error, and returns nil only
// after durable commit. It must also purge expired data at rest. There is no
// in-memory fallback. The host provisions the FileStore key.
type Store interface {
	Update(ctx context.Context, edit func(map[Key]Record) error) error
}

type Ledger struct {
	store Store
	now   func() time.Time
	check Check
	box   cipher.AEAD
}

// Open requires the previous owner to have stopped. Recover before publishing.
func Open(ctx context.Context, store Store, now func() time.Time, check Check, key []byte) (*Ledger, error) {
	if store == nil || now == nil || check == nil || len(key) != 32 {
		return nil, unavailable
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, unavailable
	}
	box, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, unavailable
	}
	l := &Ledger{store, now, check, box}
	err = l.update(ctx, func(rows map[Key]Record, at time.Time) error {
		for k, r := range rows {
			if r.State == "running" {
				r.State = "indeterminate"
				r.Expires = at.Add(retention)
				rows[k] = r
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return l, nil
}

func (l *Ledger) update(ctx context.Context, edit func(map[Key]Record, time.Time) error) error {
	var decision error
	edited := false
	err := l.store.Update(ctx, func(rows map[Key]Record) error {
		if edited || rows == nil || len(rows) > capacity {
			decision = ioFailure
			return decision
		}
		edited = true
		at := l.now()
		for k, r := range rows {
			switch r.State {
			case "running":
				continue
			case "indeterminate", "succeeded", "failed", "cancelled":
				if r.Expires.IsZero() {
					return ioFailure
				}
				if !at.Before(r.Expires) {
					delete(rows, k)
				}
			default:
				return ioFailure
			}
		}
		decision = edit(rows, at)
		return decision
	})
	if decision != nil {
		return decision
	}
	if err != nil || !edited {
		return ioFailure
	}
	return nil
}

func (l *Ledger) authorize(ctx context.Context, s Subject, method, id string) error {
	if l == nil || l.check == nil || s.Identity == "" || s.Generation == 0 {
		return unavailable
	}
	if err := l.check(ctx, s, method, id); err != nil {
		if code, ok := err.(protocol.Code); ok {
			if _, known := code.Number(); known {
				return code
			}
		}
		return unavailable
	}
	return nil
}

func keyFor(s Subject, id string) Key {
	return Key{sha256.Sum256([]byte(s.Identity)), s.Generation, id}
}

// Ticket belongs only to the successful claimant. The bound request is
// transient and retained only to validate the owner's completion.
type Ticket struct {
	ledger  *Ledger
	key     Key
	attempt [16]byte
	call    protocol.Call
}

// Begin returns either a fresh ticket, a previous reply rebound to this RPC,
// or an error. A duplicate never attaches a stream or acquires a ticket.
func (l *Ledger) Begin(ctx context.Context, s Subject, raw []byte) (*Ticket, []byte, error) {
	req, err := protocol.Decode(protocol.Request, raw)
	if err != nil {
		return nil, nil, err
	}
	method := req["method"].(string)
	params := req["params"].(protocol.Object)
	id, write := params["request_id"].(string)
	if !write || method == "pair.complete" {
		return nil, nil, protocol.ErrMethod
	}
	if err = l.authorize(ctx, s, method, id); err != nil {
		return nil, nil, err
	}
	call, err := protocol.Bind(raw)
	if err != nil {
		return nil, nil, err
	}
	k := keyFor(s, id)
	sum := digest(params["payload"].(protocol.Object))
	var prev Record
	var ticket *Ticket
	err = l.update(ctx, func(rows map[Key]Record, _ time.Time) error {
		if r, found := rows[k]; found {
			if r.Method != method || r.Digest != sum {
				return conflict
			}
			if r.Rules != rules(ctx) {
				return protocol.Code("ERR_AUTH_REVOKED")
			}
			switch r.State {
			case "running":
				return busy
			case "succeeded", "failed", "cancelled":
				prev = r
				return nil
			default:
				return unavailable
			}
		}
		if len(rows) >= capacity {
			return busy
		}
		ticket = &Ticket{ledger: l, key: k, call: call}
		rand.Read(ticket.attempt[:])
		rows[k] = Record{Rules: rules(ctx), Method: method, State: "running", Digest: sum, Attempt: ticket.attempt}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if ticket != nil {
		return ticket, nil, nil
	}
	reply, err := l.unseal(k, prev)
	if err != nil {
		return nil, nil, err
	}
	reply["id"] = req["id"]
	b, err := call.EncodeResponse(reply)
	return nil, b, err
}

// Status handles only a validated node.request_status request. Missing,
// expired and other subjects' keys are indistinguishable.
func (l *Ledger) Status(ctx context.Context, s Subject, raw []byte) ([]byte, error) {
	req, err := protocol.Decode(protocol.Request, raw)
	if err != nil {
		return nil, err
	}
	if req["method"] != statusMethod {
		return nil, protocol.ErrMethod
	}
	id := req["params"].(protocol.Object)["payload"].(protocol.Object)["request_id"].(string)
	if err = l.authorize(ctx, s, statusMethod, id); err != nil {
		return nil, err
	}
	k := keyFor(s, id)
	var r Record
	var found bool
	err = l.update(ctx, func(rows map[Key]Record, _ time.Time) error {
		r, found = rows[k]
		return nil
	})
	if err != nil {
		return nil, err
	}
	result := protocol.Object{"state": "unknown"}
	if found && r.Rules == rules(ctx) {
		if err = l.authorize(ctx, s, r.Method, id); err != nil {
			return nil, err
		}
		result["state"], result["method"] = r.State, r.Method
		if r.State != "running" && r.State != "indeterminate" {
			reply, err := l.unseal(k, r)
			if err != nil {
				return nil, err
			}
			if r.State == "succeeded" {
				result["result"] = reply["result"]
			} else {
				result["error"] = reply["error"]
			}
		}
	}
	call, err := protocol.Bind(raw)
	if err != nil {
		return nil, err
	}
	return call.EncodeResponse(protocol.Object{"jsonrpc": "2.0", "id": req["id"], "result": result})
}

// Bind the encrypted reply to the request and attempt, including its state.
func associated(k Key, r Record) []byte {
	b, _ := json.Marshal([]any{k, r.Method, r.Digest, r.Attempt, r.State, r.Rules})
	return b
}

func (l *Ledger) unseal(k Key, r Record) (protocol.Object, error) {
	b, err := l.box.Open(nil, nil, []byte(r.Sealed), associated(k, r))
	if err != nil {
		return nil, ioFailure
	}
	var reply protocol.Object
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.UseNumber()
	if decoder.Decode(&reply) != nil || reply == nil {
		return nil, ioFailure
	}
	return reply, nil
}

// Finish accepts a confirmed response, including ERR_CANCELLED only for
// confirmed cancellation. Pass nil when the effect is uncertain. Use a
// separate bounded cleanup context even after caller cancellation.
func (t *Ticket) Finish(ctx context.Context, raw []byte) error {
	if t == nil || t.ledger == nil {
		return unavailable
	}
	state := "indeterminate"
	var body []byte
	if raw != nil {
		reply, err := t.call.DecodeResponse(raw)
		if err != nil {
			return err
		}
		state = "succeeded"
		if failure, ok := reply["error"].(protocol.Object); ok {
			state = "failed"
			if failure["data"].(protocol.Object)["error_code"] == "ERR_CANCELLED" {
				state = "cancelled"
			}
		}
		body, err = t.call.EncodeResponse(reply)
		if err != nil {
			return err
		}
		if len(body) > protocol.MaxControl-2048 {
			return protocol.ErrLimit
		}
	}
	return t.ledger.update(ctx, func(rows map[Key]Record, at time.Time) error {
		r, ok := rows[t.key]
		if !ok || r.State != "running" || r.Attempt != t.attempt {
			return conflict
		}
		r.State = state
		r.Expires = at.Add(retention)
		if body != nil {
			r.Sealed = string(t.ledger.box.Seal(nil, nil, body, associated(t.key, r)))
		}
		rows[t.key] = r
		return nil
	})
}
