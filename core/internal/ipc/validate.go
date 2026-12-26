package ipc

import (
	"slices"
	"strings"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

func parseMessage(b []byte) (Object, error) {
	o, err := protocol.ParseObject(b)
	if err != nil {
		return nil, err
	}
	if !validMessage(o, b) {
		return nil, protocol.ErrRequest
	}
	return o, nil
}

func validMessage(o Object, b []byte) bool {
	if o["jsonrpc"] == "2.0" {
		if !ValidID(str(o, "id")) || containsSecret(o) {
			return false
		}
		if exact(o, "jsonrpc", "id", "result") {
			_, ok := o["result"].(Object)
			return ok
		}
		_, err := protocol.Decode(protocol.Failure, b)
		return err == nil
	}
	gen := number(o, "generation")
	id := str(o, "request_id")
	switch str(o, "op") {
	case "hello":
		_, err := DecodeHello(b)
		return err == nil
	case "ping", "pause", "cancel", "stream":
		return exact(o, "op")
	case "state":
		return exact(o, "op", "generation", "state") && gen > 0 && SessionState(str(o, "state")).Valid()
	case "hosts", "watch":
		return exact(o, "op", "id") && ValidID(str(o, "id"))
	case "visible":
		return exact(o, "op", "generation") && gen > 0
	case "notice":
		state := NoticeState(str(o, "state"))
		source, a := o["source"].(string)
		method, c := o["method"].(string)
		return exact(o, "op", "generation", "state", "method", "source") && gen > 0 && a && c && state.Valid() &&
			(state == NoticeControlled && ValidID(source) && (method == "" || ValidTarget(method)) || state != NoticeControlled && source == "" && method == "")
	case "blob":
		n, ok := parseExactUint64(o["bytes"])
		return exact(o, "op", "bytes", "sha256") && ok && n <= MaxSyncBlob && ValidSHA256Hex(str(o, "sha256"))
	case "call":
		if !ValidTarget(str(o, "target")) || !(exact(o, "op", "target", "rpc") || gen > 0 && o["target"] == "local" && exact(o, "op", "target", "rpc", "generation")) {
			return false
		}
		rpc, ok := o["rpc"].(Object)
		if !ok || rpc["method"] == "pair.complete" {
			return false
		}
		_, err := protocol.Encode(protocol.Request, rpc)
		return err == nil
	case "admin":
		args, ok := o["args"].(Object)
		return ok && exact(o, "op", "verb", "args", "request_id") && ValidUUIDv7(id) && validArgs(str(o, "verb"), args)
	case "reveal":
		return exact(o, "op", "uri", "request_id") && ValidUUIDv7(id) && validURI(str(o, "uri"))
	case "shown":
		return exact(o, "op", "request_id") && ValidUUIDv7(id)
	}
	return false
}

func containsSecret(v any) bool {
	switch x := v.(type) {
	case Object:
		for k, item := range x {
			if strings.EqualFold(k, "uri") || containsSecret(k) || containsSecret(item) {
				return true
			}
		}
	case []any:
		for _, item := range x {
			if containsSecret(item) {
				return true
			}
		}
	case string:
		return strings.Contains(strings.ToLower(x), "octact://pair")
	}
	return false
}

func validURI(s string) bool {
	return strings.HasPrefix(s, "octact://pair?") && len(s) > 14 && len(s) <= 2048 && !strings.ContainsAny(s, " \r\n\t#")
}

func scopes(v any) bool {
	a, ok := v.([]any)
	if !ok || len(a) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, x := range a {
		s, _ := x.(string)
		if !slices.Contains([]string{"readonly", "exec", "sync", "gui.inspect", "gui.input", "tunnel"}, s) || seen[s] {
			return false
		}
		seen[s] = true
	}
	return seen["readonly"] && (!seen["gui.input"] || seen["gui.inspect"])
}

func validArgs(verb string, a Object) bool {
	fp := ValidNonce(str(a, "fp"))
	name := str(a, "name")
	switch verb {
	case "route":
		_, enabled := a["enabled"].(bool)
		return exact(a, "name", "fp", "enabled") && name != "local" && protocol.ValidAlias(name) && fp && enabled
	case "workbench", "identity", "inspect", "pending", "resume":
		return len(a) == 0
	case "peers":
		return exact(a, "direction") && (a["direction"] == "inbound" || a["direction"] == "outbound")
	case "serve":
		return exact(a, "listen") && str(a, "listen") != "" || exact(a, "off") && a["off"] == true
	case "invite":
		return len(a) == 0 || exact(a, "grant") && scopes(a["grant"])
	case "pair":
		return exact(a, "name", "uri") && name != "local" && ValidTarget(name) && validURI(str(a, "uri"))
	case "approve":
		return exact(a, "id", "fp") && fp && str(a, "id") != ""
	case "reject":
		return exact(a, "id") && str(a, "id") != ""
	case "grant":
		return exact(a, "generation", "scopes", "fp") && fp && number(a, "generation") > 0 && scopes(a["scopes"])
	case "revoke":
		return (exact(a, "fp") || exact(a, "fp", "generation") && number(a, "generation") > 0) && fp
	case "forget":
		return (exact(a, "name") || exact(a, "name", "fp") && fp) && name != "local" && ValidTarget(name)
	case "policy":
		return exact(a, "action") && (a["action"] == "check" || a["action"] == "apply")
	case "audit":
		if a["action"] != "search" || str(a, "from") == "" || str(a, "to") == "" {
			return false
		}
		for k, v := range a {
			if _, ok := v.(string); !ok || !slices.Contains([]string{"action", "from", "to", "direction", "subject", "method", "request_id", "result", "cursor", "export"}, k) {
				return false
			}
		}
		return true
	}
	return false
}

func validResult(verb string, r Object) bool {
	switch verb {
	case "workbench":
		st, ok := r["status"].(Object)
		routes, list := r["routes"].([]any)
		pending, hasID := r["pending"].(string)
		if !ok || !list || !hasID || (pending != "" && !ValidID(pending)) || len(routes) > 64 || !validResult("inspect", st) || !exact(r, "mode", "listening", "status", "pending", "name", "os", "active", "policy", "routes") {
			return false
		}
		if _, ok := r["listening"].(bool); !ok || r["mode"] != "restricted" && r["mode"] != "desktop" && r["mode"] != "unregistered" {
			return false
		}
		if active := r["active"]; active != nil {
			row, ok := active.(Object)
			if !ok || !exact(row, "source", "action") || !protocol.ValidAlias(str(row, "source")) || !slices.Contains(protocol.RuntimeMethods(), str(row, "action")) {
				return false
			}
		}
		if summary := r["policy"]; summary != nil {
			row, ok := summary.(Object)
			if !ok || !exact(row, "targets", "maximum", "read", "write", "protected", "programs", "generation", "path") || number(row, "generation") == 0 {
				return false
			}
		}
		for _, v := range routes {
			row, ok := v.(Object)
			if !ok || !exact(row, "name", "scopes", "endpoint", "enabled", "subject") {
				return false
			}
		}
		return true
	case "identity":
		return exact(r, "instance", "name", "os", "fp") && ports.ValidInstanceID(str(r, "instance")) && str(r, "name") != "" && str(r, "os") != "" && ValidNonce(str(r, "fp"))
	case "inspect":
		for _, k := range []string{"enabled", "paused", "policy_valid", "audit_ready", "indicator_ready"} {
			if _, ok := r[k].(bool); !ok {
				return false
			}
		}
		_, ok := parseExactUint64(r["residual_count"])
		_, listen := r["listen"].(string)
		return ok && (listen || r["listen"] == nil) && exact(r, "enabled", "listen", "paused", "policy_valid", "audit_ready", "indicator_ready", "residual_count")
	case "pending", "peers", "hosts", "audit":
		items, ok := r["items"].([]any)
		if !ok || verb == "audit" && !exact(r, "items", "next_cursor") || verb != "audit" && !exact(r, "items") {
			return false
		}
		limit := 64
		if verb == "audit" {
			limit = 100
		} else if verb == "pending" {
			limit = 1
		}
		if len(items) > limit {
			return false
		}
		for _, item := range items {
			row, ok := item.(Object)
			if !ok {
				return false
			}
			switch verb {
			case "hosts":
				_, online := row["online"].(bool)
				_, platform := row["os"].(string)
				_, latency := parseExactUint64(row["latency_ms"])
				if !exact(row, "alias", "os", "online", "latency_ms") || !ValidTarget(str(row, "alias")) || row["alias"] == "local" || !online && row["online"] != nil || !platform && row["os"] != nil || !latency && row["latency_ms"] != nil {
					return false
				}
			case "pending":
				if !exact(row, "id", "name", "fp", "os", "scopes", "expires_at") {
					return false
				}
			case "peers":
				if !exact(row, "name", "fp", "generation", "scopes", "enabled") {
					return false
				}
			}
		}
		return true
	case "pair":
		return exact(r, "node_id", "scopes") && ValidNonce(str(r, "node_id")) && scopes(r["scopes"])
	case "invite":
		return exact(r, "expires_at", "scopes") && str(r, "expires_at") != "" && scopes(r["scopes"])
	case "grant":
		return exact(r, "generation", "scopes") && number(r, "generation") > 0 && scopes(r["scopes"])
	case "check":
		return exact(r, "valid") && r["valid"] == true
	case "apply":
		return exact(r, "generation") && number(r, "generation") > 0
	default:
		return exact(r, "ok") && r["ok"] == true
	}
}
