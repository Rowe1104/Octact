package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
)

// Invocation describes an operation before connection-specific RPC IDs are assigned.
type Invocation struct {
	Target, Method, RequestID string
	TimeoutMS                 int
	Payload                   Object
}

// Delta delegates local source authorization, manifest comparison and (unless
// DryRun) the journaled upload to the client. No caller-controlled stream.
type Delta struct {
	Target, Source, Root, RequestID string
	TimeoutMS                       int
	DryRun                          bool
}

type HostInfo struct {
	Alias     string  `json:"alias"`
	OS        *string `json:"os"`
	Online    *bool   `json:"online"`
	LatencyMS *int64  `json:"latency_ms"`
}

type Reply struct {
	Result, Error Object
	Capture       []byte
}

func HostsReply(items []HostInfo, err error) (Reply, error) {
	if items == nil {
		items = []HostInfo{}
	}
	return Reply{Result: Object{"items": items}}, err
}

// FailureEnvelope never forwards backend messages, payloads or hints to a user or model.
func FailureEnvelope(err error, id string) (Object, int) {
	var code Code
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		code = "ERR_TIMEOUT"
	case errors.Is(err, context.Canceled):
		code = "ERR_CANCELLED"
	case !errors.As(err, &code):
		code = ErrInternal
	}
	exit, known := code.ExitStatus()
	if !known {
		code, exit = ErrInternal, 50
	}
	n, _ := code.Number()
	data := Object{"error_code": string(code), "retryable": false}
	env := Object{"ok": false, "error": Object{"code": n, "message": string(code), "data": data}}
	if id != "" {
		env["request_id"] = id
		data["request_id"] = id
	}
	return env, exit
}

// Outcome is the common CLI and MCP envelope. Reparse to reject replacement
// characters (including those inserted by encoding/json) and normalize numbers.
func Outcome(req Invocation, r Reply, err error) (Object, int) {
	id := req.RequestID
	if err != nil {
		return FailureEnvelope(err, id)
	}
	if r.Error != nil {
		code, ok := ErrorCode(r.Error)
		if !ok || r.Result != nil {
			return FailureEnvelope(ErrInternal, id)
		}
		return FailureEnvelope(code, id)
	}
	if req.Method == "gui.capture" {
		if e := VerifyCapture(r.Result, r.Capture); e != nil {
			return FailureEnvelope(e, id)
		}
	}
	if r.Result == nil {
		return FailureEnvelope(ErrInternal, id)
	}
	var raw bytes.Buffer
	enc := json.NewEncoder(&raw)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(r.Result); err != nil {
		return FailureEnvelope(ErrEncoding, id)
	}
	result, err := parse(bytes.TrimSuffix(raw.Bytes(), []byte{'\n'}), MaxControl)
	if err != nil {
		return FailureEnvelope(err, id)
	}
	c, err := loadContract()
	if err != nil {
		return FailureEnvelope(ErrInternal, id)
	}
	if base, ok := c.methods[req.Method]; ok {
		if c.defs[base+"Result"].Validate(result) != nil {
			return FailureEnvelope(ErrRequest, id)
		}
		// Only the delta client knows the changes sent on the wire.
		if req.Method != "sync.apply" {
			if err := checkResult(req.Method, req.Payload, result); err != nil {
				return FailureEnvelope(err, id)
			}
		}
	}
	env := Object{"ok": true, "result": result}
	if id != "" {
		env["request_id"] = id
	}
	if req.Method == "exec.run" && number(result["exit_code"]) != 0 {
		env["ok"] = false
		return env, 50
	}
	return env, 0
}
