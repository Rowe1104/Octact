package node

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

// Grants belong to one foreground process. Resolve only full IDs at start
// and check the currently paired identity on every invocation.
func (e *Engine) StartLANExec(parent context.Context, args []string) error {
	if !ports.StatusOnly(e.native) || e.lan == nil {
		return protocol.ErrUnavailable
	}
	if len(args) == 0 || len(args)%2 != 0 {
		return protocol.ErrParams
	}
	peers := make(map[string]uint64)
	for len(args) > 0 {
		if args[0] != "--allow-exec" || !config.ValidFingerprint(args[1]) {
			return protocol.ErrParams
		}
		peers[args[1]] = 0
		args = args[2:]
	}
	return e.start(parent, startOptions{execPeers: peers})
}

func (e *Engine) execLAN(ctx context.Context, raw json.RawMessage) (json.RawMessage, string, error) {
	args, err := protocol.ParseObject(raw)
	if err != nil {
		return nil, "", protocol.ErrParams
	}
	host, _ := args["host"].(string)
	if !config.Label(host) || strings.EqualFold(host, "local") {
		return nil, "", protocol.ErrParams
	}
	h, ok := e.store.Find(host)
	if !ok || config.ValidFingerprint(host) && h.NodeID != host {
		return nil, "", protocol.Code("ERR_UNKNOWN_HOST")
	}
	// Removal and re-pairing must not silently restore an expired grant.
	registration, granted := e.execPeers[h.NodeID]
	if !granted || h.Registration != registration || h.NodeID == e.store.Settings().NodeID {
		return nil, h.NodeID, protocol.ErrUnavailable
	}
	delete(args, "host")
	timeout, ok := validateLANExec(args)
	if !ok {
		return nil, h.NodeID, protocol.ErrParams
	}
	body, err := json.Marshal(args)
	if err != nil {
		return nil, h.NodeID, protocol.ErrParams
	}
	// Leave time for remote process cleanup and a definitive timed_out
	// receipt. A transport deadline after dispatch cannot prove termination.
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second+5*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, h.NodeID, protocol.ErrTimeout
		}
		return nil, h.NodeID, protocol.ErrCancelled
	}
	reply, err := e.callRemoteRPC(ctx, h, "exec", body)
	if err == protocol.ErrTimeout && ctx.Err() == context.Canceled {
		err = protocol.ErrCancelled
	}
	return reply, h.NodeID, err
}

// Validate the exact v2 object before sending. The full node's decoder
// accepts case-insensitive keys, nulls and implicit timeout corrections.
func validateLANExec(args protocol.Object) (int64, bool) {
	_, command := args["command"]
	_, argv := args["argv"]
	if command == argv {
		return 0, false
	}
	timeout := int64(defaultExecTimeout)
	valid := func(v any) bool {
		s, ok := v.(string)
		return ok && !strings.ContainsRune(s, 0)
	}
	for key, v := range args {
		switch key {
		case "command", "cwd":
			if !valid(v) || v == "" {
				return 0, false
			}
		case "argv":
			a, _ := v.([]any)
			if len(a) == 0 || a[0] == "" {
				return 0, false
			}
			for _, arg := range a {
				if !valid(arg) {
					return 0, false
				}
			}
		case "env":
			env, ok := v.(protocol.Object)
			if !ok {
				return 0, false
			}
			for k, value := range env {
				if k == "" || strings.ContainsAny(k, "=\x00") || !valid(value) {
					return 0, false
				}
			}
		case "timeout_sec":
			n, _ := v.(json.Number)
			seconds, err := n.Int64()
			if err != nil || seconds < 1 || seconds > maxExecTimeout {
				return 0, false
			}
			timeout = seconds
		default:
			return 0, false
		}
	}
	return timeout, true
}

// Only accept the v2 receipt or a known rejection. Never log arbitrary
// peer-supplied error strings or pass extra fields through to the caller.
func readLANExecReply(res *http.Response) (json.RawMessage, error) {
	// Two capped streams, JSON escaping (up to six bytes per byte) and framing.
	const limit = 12*maxExecOutputBytes + 4096
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, protocol.ErrOutcomeUnknown
	}
	obj, err := protocol.ParseStrictJSON(data, limit)
	if err != nil {
		return nil, protocol.ErrOutcomeUnknown
	}
	if res.StatusCode != http.StatusOK {
		code, _ := obj["error_code"].(string)
		switch protocol.Code(code) {
		case protocol.ErrParams, protocol.ErrUnavailable, protocol.ErrBusy, protocol.ErrTimeout,
			protocol.ErrCancelled, protocol.ErrNotFound, protocol.ErrLimit, protocol.ErrAuth,
			protocol.ErrIO, protocol.ErrEncoding, "ERR_EXEC_FAILED", "ERR_INVALID_PATH", "ERR_UNKNOWN_METHOD":
			return nil, protocol.Code(code)
		}
		return nil, protocol.ErrOutcomeUnknown
	}
	if len(obj) != 6 {
		return nil, protocol.ErrOutcomeUnknown
	}
	for _, key := range []string{"exit_code", "duration_ms"} {
		n, _ := obj[key].(json.Number)
		if v, err := n.Int64(); err != nil || key == "duration_ms" && v < 0 {
			return nil, protocol.ErrOutcomeUnknown
		}
	}
	for _, key := range []string{"timed_out", "truncated"} {
		if _, ok := obj[key].(bool); !ok {
			return nil, protocol.ErrOutcomeUnknown
		}
	}
	for _, key := range []string{"stdout", "stderr"} {
		out, ok := obj[key].(string)
		if !ok {
			return nil, protocol.ErrOutcomeUnknown
		}
		// Console decoding can expand a capped byte stream. Keep valid UTF-8.
		if len(out) > maxExecOutputBytes {
			end := maxExecOutputBytes
			for !utf8.RuneStart(out[end]) {
				end--
			}
			obj[key] = out[:end]
			obj["truncated"] = true
		}
	}
	return json.Marshal(obj)
}
