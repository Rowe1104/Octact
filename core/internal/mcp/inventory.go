package mcp

import (
	"context"
	"encoding/json"
	"io"
)

type CallFunc func(context.Context, string, string, json.RawMessage) (json.RawMessage, error)

type toolSpec struct {
	name        string
	description string
	schema      object
}

func v2Tools() []toolSpec {
	str := object{"type": "string"}
	num := object{"type": "number"}
	integer := object{"type": "integer"}
	boolean := object{"type": "boolean"}
	strArr := object{"type": "array", "items": str}
	strMap := object{"type": "object", "additionalProperties": str}
	obj := func(props object, required ...string) object {
		s := object{"type": "object", "properties": props, "additionalProperties": false}
		if len(required) > 0 {
			s["required"] = required
		}
		return s
	}
	return []toolSpec{
		{"hosts_list", "List local and saved remote hosts. Set ping=true to probe online status and latency.", obj(object{"ping": boolean})},
		{"host_status", "Read OS, CPU, memory, disk, shell, display and mesh status for local or a remote host.", obj(object{"host": str})},
		{"hosts_add", "Add or refresh a remote host using an octact://connect?v=2... code or manual addr+token.", obj(object{"code": str, "alias": str, "addr": str, "token": str, "fp": str, "mesh_name": str, "mesh_secret": str, "mesh_ip": str})},
		{"hosts_delete", "Delete a saved remote host by node_id or alias.", obj(object{"node_id": str, "alias": str, "host": str})},
		{"connection_code", "Generate this node's shareable v2 connection code.", obj(object{})},
		{"reset_token", "Rotate this node's access token and immediately disconnect existing inbound peers.", obj(object{})},
		{"settings", "Read current node settings.", obj(object{})},
		{"settings_update", "Update node name, listen address, EasyTier mesh settings, relay peers, or theme.", obj(object{"name": str, "listen_addr": str, "easytier_enabled": boolean, "mesh_name": str, "mesh_secret": str, "relay_peers": strArr, "theme": str})},
		{"exec", "Execute a shell command or argv on local or a remote host with process-tree cleanup.", obj(object{"host": str, "command": str, "argv": strArr, "cwd": str, "env": strMap, "timeout_sec": integer})},
		{"fs_list", "List files and directories on local or a remote host.", obj(object{"host": str, "path": str, "recursive": boolean, "max_depth": integer}, "path")},
		{"fs_read", "Read a file (by line range or byte offset/limit) on local or a remote host.", obj(object{"host": str, "path": str, "start_line": integer, "end_line": integer, "offset": integer, "limit": integer}, "path")},
		{"fs_write", "Write or append content to a file on local or a remote host.", obj(object{"host": str, "path": str, "content": str, "mode": str, "mkdir": boolean}, "path", "content")},
		{"fs_transfer", "Stream a file or directory between local and remote hosts (including remote-to-remote).", obj(object{"from_host": str, "from_path": str, "to_host": str, "to_path": str}, "from_path", "to_path")},
		{"log_tail", "Read the last N lines of a log file with optional substring or regex filtering.", obj(object{"host": str, "path": str, "lines": integer, "pattern": str, "regex": boolean}, "path")},
		{"process_list", "List managed background processes (and optional OS processes) on local or a remote host.", obj(object{"host": str, "filter": str, "include_system": boolean})},
		{"process_start", "Start a background managed process on local or a remote host.", obj(object{"host": str, "command": str, "argv": strArr, "cwd": str, "env": strMap})},
		{"process_kill", "Terminate a managed process or OS PID on local or a remote host.", obj(object{"host": str, "pid_or_id": str, "force": boolean}, "pid_or_id")},
		{"pty_open", "Open an interactive pseudo-terminal session on local or a remote host.", obj(object{"host": str, "command": str, "argv": strArr, "cwd": str, "rows": integer, "cols": integer})},
		{"pty_io", "Write input, resize, and read output from an open PTY session.", obj(object{"host": str, "pty_id": str, "input": str, "wait_ms": integer, "resize": obj(object{"rows": integer, "cols": integer}, "rows", "cols")}, "pty_id")},
		{"pty_close", "Close an interactive PTY session.", obj(object{"host": str, "pty_id": str}, "pty_id")},
		{"tunnel_open", "Forward a remote TCP address to a local 127.0.0.1 loopback port.", obj(object{"host": str, "remote_addr": str, "local_port": integer}, "remote_addr")},
		{"tunnel_list", "List active TCP port-forwarding tunnels.", obj(object{})},
		{"tunnel_close", "Close an active TCP port-forwarding tunnel.", obj(object{"tunnel_id": str}, "tunnel_id")},
		{"gui_windows", "Enumerate visible desktop windows on local or a remote host.", obj(object{"host": str})},
		{"gui_snapshot", "Read semantic UI controls of a desktop window.", obj(object{"host": str, "window": str})},
		{"gui_capture", "Capture a PNG screenshot of a desktop window.", obj(object{"host": str, "window": str})},
		{"gui_act", "Perform a desktop UI action (click, type_text, press_key, hotkey, scroll, focus, set_value).", obj(object{"host": str, "window": str, "action": str, "ref": str, "x": num, "y": num, "text": str, "keys": strArr, "delta": integer}, "action")},
		{"audit_query", "Query local human-readable audit records.", obj(object{"host": str, "direction": str, "action": str, "since": str, "until": str, "query": str, "limit": integer})},
		{"audit_export", "Export local audit records as jsonl or csv.", obj(object{"host": str, "direction": str, "action": str, "since": str, "until": str, "query": str, "limit": integer, "format": str}, "format")},
	}
}

func Serve(ctx context.Context, in io.ReadCloser, out io.Writer, version string, call CallFunc) error {
	specs := v2Tools()
	tools := make([]object, 0, len(specs))
	allowed := make(map[string]bool, len(specs))
	for _, s := range specs {
		allowed[s.name] = true
		tools = append(tools, object{
			"name":        s.name,
			"description": s.description,
			"inputSchema": s.schema,
		})
	}
	return serve(ctx, in, out, version, object{"tools": tools}, allowed, call)
}

func (s *server) callTool(ctx context.Context, name string, args object) object {
	data, err := json.Marshal(args)
	if err != nil {
		return object{"isError": true, "content": []object{{"type": "text", "text": "ERR_INVALID_PARAMS"}}}
	}
	reply, err := s.call(ctx, "mcp", name, data)
	if err != nil {
		return object{"isError": true, "content": []object{{"type": "text", "text": err.Error()}}}
	}
	return object{"isError": false, "content": []object{{"type": "text", "text": string(reply)}}}
}
