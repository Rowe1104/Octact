package mcp

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"octact/core/internal/protocol"
)

type object = protocol.Object

// Session is bound to one authenticated API lease. The implementation must
// honor cancellation, recheck policy and journal write IDs before sending.
// SyncApply with DryRun may only compare manifests. Close releases this lease.
type Session interface {
	Hosts(context.Context) ([]protocol.HostInfo, error)
	Call(context.Context, protocol.Invocation) (protocol.Reply, error)
	SyncApply(context.Context, protocol.Delta) (protocol.Reply, error)
	Close() error
}

type tool struct {
	name, method, description string
}

var tools = []tool{
	{"host_list", "", "List cached outbound aliases. Unknown values are null."},
	{"host_status", "node.status", "Read node status before operating."},
	{"host_doctor", "node.doctor", "Inspect the selected node and an optional approved endpoint."},
	{"request_status", "node.request_status", "Look up an earlier write by request_id. Never blindly retry."},
	{"exec_run", "exec.run", "Run an approved command after human authorization."},
	{"sync_delta", "sync.apply", "Compare manifests. Applying changes requires human authorization."},
	{"log_tail", "log.tail", "Read a bounded tail of an approved log."},
	{"process_manage", "process", "Manage owned jobs. Confirm before launch or kill."},
	{"pty_manage", "pty", "Manage a private terminal. Confirm writes."},
	{"tunnel_manage", "tunnel", "Manage approved TCP leases. Confirm before opening."},
	{"ui_windows", "gui.windows", "List visible windows and short-lived handles."},
	{"ui_snapshot", "gui.snapshot", "Inspect accessible controls. Refresh before acting."},
	{"ui_ocr", "gui.ocr", "Explicitly recognize text in an authorized window."},
	{"ui_act", "gui.act", "Wait for a condition or perform an explicitly approved action."},
	{"ui_capture", "gui.capture", "Capture a JPEG only on explicit request."},
}

func lookup(name string) (tool, bool) {
	for _, t := range tools {
		if t.name == name {
			return t, true
		}
	}
	return tool{}, false
}

func closed(properties object, required ...string) object {
	if required == nil {
		required = []string{}
	}
	return object{"type": "object", "properties": properties, "additionalProperties": false, "required": required}
}

// These v1 payloads are already inline. The log tool has its own stream-free
// definition. Do not expose the RPC's sync transaction or require a write ID.
func catalog() (object, error) {
	defs, err := protocol.Definitions()
	if err != nil {
		return nil, err
	}
	logInput := defs["log_tailInput"].(object)
	common := logInput["properties"].(object)
	var list []object
	for _, t := range tools {
		var schema object
		switch t.name {
		case "host_list":
			schema = closed(object{})
		case "process_manage", "pty_manage", "tunnel_manage":
			all := object{"op": object{"type": "string"}, "payload": object{"type": "object"}, "host": common["host"], "timeout_ms": common["timeout_ms"], "request_id": defs["exec_runParams"].(object)["properties"].(object)["request_id"]}
			schema = closed(all, "op", "payload")
			var branches []object
			for _, m := range protocol.RuntimeMethods() {
				if op, ok := strings.CutPrefix(m, t.method+"."); ok {
					props := defs[t.method+"_"+op+"Params"].(object)["properties"].(object)
					props["host"] = common["host"]
					props["op"] = object{"const": op}
					branches = append(branches, closed(props, "op", "payload"))
				}
			}
			schema["oneOf"] = branches
		case "ui_act", "ui_capture":
			schema = defs[t.name+"Input"].(object)
		case "log_tail":
			schema = logInput
		default:
			props := defs[strings.ReplaceAll(t.method, ".", "_")+"Params"].(object)["properties"].(object)
			props["host"] = common["host"]
			if t.name == "sync_delta" {
				path := object{"type": "string", "maxLength": 1024, "pattern": `^(/|[A-Za-z]:[\\/])`}
				props["payload"] = closed(object{"source": path, "root": path, "dry_run": object{"type": "boolean"}}, "source", "root", "dry_run")
			}
			schema = closed(props, "payload")
			if t.name == "sync_delta" {
				schema["if"] = object{"properties": object{"payload": object{"properties": object{"dry_run": object{"const": true}}}}}
				schema["then"] = object{"not": object{"required": []string{"request_id"}}}
			}
		}
		list = append(list, object{"name": t.name, "description": t.description, "inputSchema": schema})
	}
	return object{"tools": list}, nil
}

func only(obj object, keys ...string) bool {
	for k := range obj {
		if !slices.Contains(keys, k) {
			return false
		}
	}
	return true
}

func (t tool) parse(args object) (protocol.Invocation, error) {
	req := protocol.Invocation{Target: "local", TimeoutMS: 30000, Method: t.method}
	if args == nil {
		return req, protocol.ErrParams
	}
	if t.name == "host_list" {
		if len(args) > 0 {
			return req, protocol.ErrParams
		}
		return req, nil
	}
	if t.name == "ui_act" {
		switch args["op"] {
		case "wait":
			req.Method = "gui.wait"
		case "act":
		default:
			return req, protocol.ErrParams
		}
		args = withoutOp(args)
	}
	if strings.HasSuffix(t.name, "_manage") {
		op, ok := args["op"].(string)
		req.Method = t.method + "." + op
		if !ok || !slices.Contains(protocol.RuntimeMethods(), req.Method) || !only(args, "op", "host", "timeout_ms", "payload", "request_id") {
			return req, protocol.ErrParams
		}
	} else if !only(args, "host", "timeout_ms", "payload", "request_id") {
		return req, protocol.ErrParams
	}
	if v, ok := args["host"]; ok {
		host, ok := v.(string)
		if !ok || !protocol.ValidAlias(host) {
			return req, protocol.ErrParams
		}
		req.Target = host
	}
	if v, ok := args["timeout_ms"]; ok {
		n, ok := v.(json.Number)
		if !ok || !protocol.ValidTimeout(n) {
			return req, protocol.ErrParams
		}
		ms, _ := n.Float64()
		req.TimeoutMS = int(ms)
	}
	payload, ok := args["payload"].(object)
	if !ok {
		return req, protocol.ErrParams
	}
	payload = maps.Clone(payload)
	req.Payload = payload
	write := req.Method == "gui.act" || t.name == "exec_run" || (strings.HasSuffix(t.name, "_manage") && !slices.Contains([]string{"process.list", "pty.read", "tunnel.list"}, req.Method))
	if t.name == "sync_delta" {
		source, _ := payload["source"].(string)
		root, _ := payload["root"].(string)
		dry, ok := payload["dry_run"].(bool)
		if !ok || len(payload) != 3 || !protocol.AbsolutePath(source) || !protocol.AbsolutePath(root) {
			return req, protocol.ErrParams
		}
		write = !dry
	} else {
		if _, ok := payload["stream"]; ok {
			return req, protocol.ErrParams
		}
		if req.Method == "gui.capture" {
			if err := protocol.CaptureStream(payload); err != nil {
				return req, err
			}
		}
		if err := protocol.ValidateMethodPayload(req.Method, payload); err != nil {
			return req, err
		}
	}
	if v, ok := args["request_id"]; ok {
		id, ok := v.(string)
		if !write || !ok || !protocol.ValidUUIDv7(id) {
			return req, protocol.ErrParams
		}
		req.RequestID = id
	} else if write {
		id, err := protocol.NewUUIDv7(nil)
		if err != nil {
			return req, err
		}
		req.RequestID = id
	}
	return req, nil
}

func (t tool) invoke(ctx context.Context, b Session, args object) object {
	req, err := t.parse(args)
	if err != nil {
		return toolError(err, "")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(req.TimeoutMS)*time.Millisecond)
	defer cancel()
	if ctx.Err() != nil {
		return toolError(ctx.Err(), req.RequestID)
	}
	var reply protocol.Reply
	switch t.name {
	case "host_list":
		reply, err = protocol.HostsReply(b.Hosts(ctx))
	case "sync_delta":
		dry := req.Payload["dry_run"].(bool)
		reply, err = b.SyncApply(ctx, protocol.Delta{
			Target: req.Target, Source: req.Payload["source"].(string), Root: req.Payload["root"].(string),
			DryRun: dry, RequestID: req.RequestID, TimeoutMS: req.TimeoutMS,
		})
		if dry {
			req.Method = ""
			if err == nil && reply.Error == nil {
				if err = protocol.ValidatePlan(reply.Result); err != nil {
					return toolError(err, "")
				}
			}
		}
	default:
		reply, err = b.Call(ctx, req)
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	env, _ := protocol.Outcome(req, reply, err)
	return withImage(toolResult(env), reply.Capture)
}

func toolError(err error, id string) object {
	env, _ := protocol.FailureEnvelope(err, id)
	return toolResult(env)
}

func toolResult(env object) object {
	// Outcome has already normalized this object to strict JSON.
	text, _ := json.Marshal(env)
	return object{"content": []object{{"type": "text", "text": string(text)}}, "structuredContent": env, "isError": env["ok"] != true}
}
