package protocol

import (
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// These checks run only after validating the method-specific schema. All v1
// integer fields fit exactly in a float64, including exponent notation.
func number(n any) float64 {
	v, _ := n.(json.Number).Float64()
	return v
}

func privateEndpoint(endpoint Object) bool {
	ip, err := netip.ParseAddr(endpoint["ip"].(string))
	if err != nil || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip)
}

func ordered(rect Object) bool {
	a, b := rect["start"].(Object), rect["end"].(Object)
	return number(a["x"]) < number(b["x"]) && number(a["y"]) < number(b["y"])
}

func checkPayload(method string, p Object) error {
	if stream, present := p["stream"]; present && !validToken(stream) {
		return ErrStream
	}
	switch method {
	case "pair.complete":
		if !validToken(p["tok"]) {
			return ErrParams
		}
	case "node.doctor":
		if ep, ok := p["endpoint"].(Object); ok && !privateEndpoint(ep) {
			return Code("ERR_TARGET_DENIED")
		}
	case "tunnel.open":
		if !privateEndpoint(p["destination"].(Object)) {
			return Code("ERR_TARGET_DENIED")
		}
	case "exec.run", "process.launch", "pty.open":
		if argv, ok := p["argv"].([]any); ok && argv[0] == "" {
			return ErrParams
		}
	case "gui.ocr":
		if r, ok := p["region"].(Object); ok && !ordered(r) {
			return ErrParams
		}
	case "gui.wait":
		if !norm.NFC.IsNormalString(p["query"].(string)) {
			return ErrParams
		}
	case "gui.act":
		mods, _ := p["modifiers"].([]any)
		for i, m := range mods {
			if slices.Contains(mods[:i], m) {
				return ErrParams
			}
		}
	case "log.tail":
		if since, ok := p["since"].(string); ok {
			if _, err := time.Parse("2006-01-02T15:04:05.000Z", since); err != nil {
				return ErrParams
			}
		}
	case "sync.apply":
		total, err := checkItems(p["changes"].([]any))
		if err != nil {
			return err
		}
		if total != int64(number(p["bytes"])) {
			return ErrParams
		}
	}
	return nil
}

// Validate the portable spelling only. The provider still owns resolution,
// handle identity, protection rules, filesystem collisions and content hashes.
func checkItems(items []any) (int64, error) {
	var total int64
	previous := ""
	for _, item := range items {
		entry := item.(Object)
		name := entry["path"].(string)
		if name <= previous || !norm.NFC.IsNormalString(name) || strings.ContainsAny(name, "\\:") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return 0, ErrParams
		}
		for _, part := range strings.Split(name, "/") {
			if part == "" || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
				return 0, ErrParams
			}
		}
		if entry["kind"] == "file" {
			total += int64(number(entry["size"]))
		}
		previous = name
	}
	return total, nil
}

func checkResult(method string, p, r Object) error {
	switch method {
	case "node.status", "pair.complete":
		if !validToken(r["node_id"]) {
			return ErrRequest
		}
		scopes := r["scopes"].([]any)
		if slices.Contains(scopes, "gui.input") && !slices.Contains(scopes, "gui.inspect") {
			return ErrRequest
		}
		if method == "node.status" && r["gui_ready"] != (r["gui_unavailable_reason"] == nil) {
			return ErrRequest
		}
	case "node.doctor":
		if (p["endpoint"] == nil) != (r["tcp"] == "skipped") {
			return ErrRequest
		}
	case "node.request_status":
		if failure, ok := r["error"].(Object); ok && !matchesError(failure, p["request_id"]) {
			return ErrRequest
		}
		if r["state"] == "succeeded" && r["method"] == "exec.run" {
			return checkResult("exec.run", nil, r["result"].(Object))
		}
	case "exec.run":
		if len(r["stdout"].(string))+len(r["stderr"].(string)) > 512<<10 {
			return ErrLimit
		}
	case "pty.write":
		if int(number(r["written_bytes"])) != len(p["text"].(string)) {
			return ErrRequest
		}
	case "pty.read":
		size := len(r["text"].(string))
		if size > int(number(p["max_bytes"])) {
			return ErrLimit
		}
		if number(r["next_offset"]) != number(p["offset"])+float64(size) {
			return ErrRequest
		}
	case "sync.manifest":
		_, err := checkItems(r["items"].([]any))
		return err
	case "sync.apply":
		changes, matched := p["changes"].([]any), r["matched"].([]any)
		if len(changes) != len(matched) {
			return ErrRequest
		}
		for i, path := range matched {
			if changes[i].(Object)["path"] != path {
				return ErrRequest
			}
		}
	case "log.tail":
		lines := r["lines"].([]any)
		if p["stream"] != nil && len(lines) != 0 {
			return ErrStream
		}
		if len(lines) > int(number(p["lines"])) {
			return ErrLimit
		}
		total := 0
		for _, v := range lines {
			n := len(v.(string))
			total += n
			if n > MaxLine || total > 512<<10 {
				return ErrLimit
			}
		}
	case "gui.capture":
		if number(r["bytes"]) > MaxJPEG {
			return ErrLimit
		}
	case "gui.snapshot", "gui.ocr":
		for _, item := range r["items"].([]any) {
			if !ordered(item.(Object)["bounds"].(Object)) {
				return ErrRequest
			}
		}
	case "tunnel.list":
		for _, item := range r["items"].([]any) {
			if !privateEndpoint(item.(Object)["destination"].(Object)) {
				return ErrRequest
			}
		}
	}
	return nil
}
