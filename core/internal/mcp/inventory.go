package mcp

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"octact/core/internal/protocol"
)

type CallFunc func(context.Context, string, string, json.RawMessage) (json.RawMessage, error)

type toolSpec struct {
	name, category, description string
	schema                      object
}

// Build both the protocol inventory and the enforcement rules from one allowlist.
var tools = describeGUI(inventory())

func inventory() []toolSpec {
	text := object{"type": "string"}
	str := object{"type": "string", "minLength": 1}
	host := object{"type": "string", "minLength": 1, "maxLength": 128, "default": "local", "description": "Saved alias or node ID. Defaults to local."}
	local := object{"type": "string", "enum": []string{"local"}, "default": "local", "description": "Local registry."}
	integer := func(lo, hi int64) object { return object{"type": "integer", "minimum": lo, "maximum": hi} }
	choice := func(v ...string) object { return object{"type": "string", "enum": v} }
	boolean := object{"type": "boolean"}
	num := object{"type": "number", "minimum": 0, "maximum": 1, "description": "Normalized physical client coordinate (0..1)."}
	argv := object{"type": "array", "items": text, "minItems": 1}
	env := object{"type": "array", "minItems": 1, "items": str, "description": "Environment overrides, one KEY=value string per item."}
	size := integer(1, 500)
	window := object{"type": "string", "minLength": 1, "description": "Window ID from gui_windows or a title substring."}
	obj := func(props object, required ...string) object {
		if props["host"] == nil {
			props["host"] = host
		}
		s := object{"type": "object", "properties": props, "additionalProperties": false}
		if len(required) > 0 {
			s["required"] = required
		}
		return s
	}
	command := func(timeout bool) object {
		props := object{"command": str, "argv": argv, "cwd": str, "env": env}
		if timeout {
			props["timeout_sec"] = integer(1, 3600)
		} else {
			props["visible"] = object{"type": "boolean", "default": false, "description": "Windows only. With argv, request a visible GUI. Does not request activation by default."}
			props["foreground"] = object{"type": "boolean", "default": false, "description": "Only if explicitly authorized to open and interact. Requires explicit host, visible=true and direct argv. Windows may deny foreground."}
		}
		s := obj(props)
		if !timeout {
			s["if"] = object{"required": []string{"command"}}
			s["then"] = object{"properties": object{"visible": object{"const": false}}}
			s["allOf"] = []object{{
				"if":   object{"required": []string{"foreground"}, "properties": object{"foreground": object{"const": true}}},
				"then": object{"required": []string{"host", "argv", "visible"}, "properties": object{"visible": object{"const": true}}},
			}}
		}
		s["oneOf"] = []object{{"required": []string{"command"}}, {"required": []string{"argv"}}}
		return s
	}
	guiAction := func(props object) object {
		s := obj(props, "window", "action")
		// Activation targets an exact HWND and PID and carries no input.
		s["if"] = object{"properties": object{"action": object{"const": "activate"}}}
		s["then"] = object{
			"required":             []string{"pid"},
			"properties":           object{"host": host, "action": choice("activate"), "window": object{"type": "string", "pattern": "^[1-9][0-9]{0,19}$"}, "pid": props["pid"]},
			"additionalProperties": false,
		}
		return s
	}
	return []toolSpec{
		{"hosts_list", "hosts", "Discover local and saved hosts. Set ping=true for live latency and availability. 列举主机并可探测在线状态。", obj(object{"host": local, "ping": boolean})},
		{"host_status", "hosts", "Inspect OS, shell, memory, disk, display and mesh. 查看主机环境与资源余量。", obj(object{})},
		{"exec", "command", "Run a shell command or exact argv, with a 60 s default timeout. 执行命令并返回退出码和输出。", command(true)},
		{"fs_list", "files", "List up to 5000 entries. Recursive depth defaults to 3. 列出目录并可限制递归深度。", obj(object{"path": str, "recursive": boolean, "max_depth": integer(1, 5000)}, "path")},
		{"fs_read", "files", "Read text by 1-based line range or byte offset and byte limit. 按行或字节分片读取文本。", obj(object{"path": str, "start_line": integer(1, 1<<53-1), "end_line": integer(1, 1<<53-1), "offset": integer(0, 1<<53-1), "limit": integer(1, 4<<20)}, "path")},
		{"fs_write", "files", "Write UTF-8 text, overwriting by default. 写入或追加文本，mkdir 可创建父目录。", obj(object{"path": str, "content": text, "mode": choice("overwrite", "append"), "mkdir": boolean}, "path", "content")},
		{"fs_transfer", "files", "Transfer files or merge trees. host means to_host. Check transfer_protocol, transferred_bytes, reused_bytes, resumed_bytes and payload_bytes when sync-1 is negotiated. 中断后先核实目的端，再以相同参数恢复未完成的传输。", obj(object{"from_host": host, "from_path": str, "to_host": host, "to_path": str}, "from_path", "to_path")},
		{"log_tail", "logs", "Tail the last matching lines (default 100) using text or regex. 筛选日志尾部。", obj(object{"path": str, "lines": integer(1, 5000), "pattern": str, "regex": boolean}, "path")},
		{"process_list", "process", "Inspect managed output and optionally system processes. 查询托管与系统进程。", obj(object{"filter": str, "include_system": boolean})},
		{"process_start", "process", processStartGuide, command(false)},
		{"process_kill", "process", "Stop a verified process by managed ID or decimal PID string. 按托管 ID 或 PID 终止进程。", obj(object{"pid_or_id": str, "force": boolean}, "pid_or_id")},
		{"pty_open", "terminal", "Open an interactive shell or program and return pty_id. 创建交互终端。", obj(object{"command": str, "argv": argv, "cwd": str, "rows": size, "cols": size})},
		{"pty_io", "terminal", "Send input, optionally resize with rows and cols, then drain output. 读写终端并可调整尺寸。", obj(object{"pty_id": str, "input": text, "wait_ms": integer(0, 30000), "rows": size, "cols": size}, "pty_id")},
		{"pty_close", "terminal", "Close a terminal on its original host. 释放指定终端。", obj(object{"pty_id": str}, "pty_id")},
		{"tunnel_open", "tunnels", "Forward local loopback to host-side address:port. Port 0 allocates a port. 建立本机回环端口转发。", obj(object{"remote_addr": str, "local_port": integer(0, 65535)}, "remote_addr")},
		{"tunnel_list", "tunnels", "List active forwards owned by this node. 查看本机转发列表。", obj(object{"host": local})},
		{"tunnel_close", "tunnels", "Close a local forward by tunnel ID. 按 ID 关闭本机转发。", obj(object{"host": local, "tunnel_id": str}, "tunnel_id")},
		{"gui_windows", "desktop", "List windows and display geometry. 列出窗口 ID、标题和边界。", obj(object{})},
		{"gui_snapshot", "desktop", "Inspect controls and refresh references. 获取控件树和引用。", obj(object{"window": window, "query": str, "max_elements": integer(1, 10000), "since": str})},
		{"gui_capture", "desktop", "Capture a window (default foreground) OR visible display ID as PNG/JPEG plus physical geometry. 截取窗口或显示器。", obj(object{"window": window, "display": str, "max_edge": integer(1, 16384), "format": choice("png", "jpeg"), "quality": integer(1, 100)})},
		{"gui_ocr", "desktop", "Read text offline in a pinned window. 只读离线识别。", obj(object{
			"window": object{"type": "string", "minLength": 1, "maxLength": 512, "description": "Exact window ID from gui_windows."}, "pid": integer(1, 4294967295),
			"region":   object{"type": "array", "items": integer(0, 24<<20), "minItems": 4, "maxItems": 4, "description": "[left,top,width,height] in original window physical pixels, including frame. Positive size. Default whole window."},
			"mode":     object{"type": "string", "enum": []string{"auto", "basic", "enhanced"}, "default": "auto", "description": "Per call. Simple clear labels: basic. Complex debugging or small mixed text: enhanced. Auto uses target capabilities."},
			"language": object{"type": "string", "enum": []string{"zh-CN", "en-US"}, "default": "zh-CN", "description": "Basic OCR language. Enhanced OCR always uses the same multilingual model."},
			"max_edge": integer(1, 4096), "timeout_ms": integer(1, 30000),
		}, "window", "pid")},
		{"gui_act", "desktop", "Use a fresh ref OR normalized client x,y. Drag path [x0,y0,x1,y1,...]. Hotkey keys [Ctrl,E]. Check verification after delivery. 操作控件、输入文本或发送按键。", guiAction(object{
			"window": window, "pid": integer(1, 4294967295),
			"modifiers": object{"type": "array", "items": str, "minItems": 1, "maxItems": 4},
			"path":      object{"type": "array", "items": num, "minItems": 4, "maxItems": 256},
			"action":    choice("activate", "click", "right_click", "double_click", "middle_click", "drag", "invoke", "select", "toggle", "expand", "collapse", "scroll_into_view", "type_text", "press_key", "hotkey", "scroll", "focus", "set_value"),
			"ref":       str, "x": num, "y": num, "text": text, "keys": object{"type": "array", "items": str, "minItems": 1}, "delta": integer(-2147483648, 2147483647),
		})},
		{"gui_wait", "desktop", "Wait on the target host for text or enabled name/value in a window, or window_title. Does not act. 等待控件或弹窗。", obj(object{
			"window": window, "pid": integer(1, 4294967295), "text": str, "enabled": str, "window_title": str, "timeout_ms": integer(1, 30000),
			"foreground_check": object{"type": "string", "minLength": 32, "maxLength": 32, "pattern": "^[0-9a-fA-F]{32}$", "description": "Windows only. One-use reference from an eligible window_pattern error. Requires the same exact window ID and pid. Do not mix with text, enabled or window_title."},
		})},
		{"audit_query", "audit", "Filter the local audit by host, action or RFC3339 time. The default filter is local. 查询本机脱敏审计。", obj(object{"host": host, "direction": choice("local", "inbound", "outbound"), "action": str, "since": str, "until": str, "query": str, "limit": integer(1, 2000)})},
	}
}

func lookup(name string) *toolSpec {
	for i := range tools {
		if tools[i].name == name {
			return &tools[i]
		}
	}
	return nil
}
func Allowed(name string) bool { return lookup(name) != nil }

func matches(s object, v any) bool {
	switch s["type"] {
	case "string":
		x, ok := v.(string)
		if !ok {
			return false
		}
		if s["minLength"] != nil && x == "" {
			return false
		}
		if limit, ok := s["maxLength"].(int); ok && utf8.RuneCountInString(x) > limit {
			return false
		}
		if excluded, ok := s["not"].(object); ok && excluded["const"] == x {
			return false
		}
		choices, ok := s["enum"].([]string)
		return !ok || slices.Contains(choices, x)
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "number", "integer":
		n, ok := v.(json.Number)
		if !ok {
			return false
		}
		if s["type"] == "number" {
			_, err := n.Float64()
			return err == nil
		}
		i, err := n.Int64()
		return err == nil && i >= s["minimum"].(int64) && i <= s["maximum"].(int64)
	case "array":
		a, ok := v.([]any)
		if !ok || len(a) == 0 {
			return false
		}
		for _, x := range a {
			if !matches(s["items"].(object), x) {
				return false
			}
		}
		return true
	}
	return false
}

// Normalize only after validating the complete input, before routing to a host.
func normalize(t *toolSpec, a object) bool {
	required, _ := t.schema["required"].([]string)
	for _, key := range required {
		if a[key] == nil {
			return false
		}
	}
	props := t.schema["properties"].(object)
	for k, v := range a {
		field, ok := props[k].(object)
		if !ok || !matches(field, v) {
			return false
		}
	}
	switch t.name {
	case "exec", "process_start", "pty_open":
		if a["foreground"] == true {
			host, _ := a["host"].(string)
			if strings.TrimSpace(host) == "" || a["visible"] != true || a["argv"] == nil {
				return false
			}
		} else {
			delete(a, "foreground")
		}
		if a["visible"] == false {
			delete(a, "visible") // Preserve the legacy wire format for background starts.
		}
		if entries, ok := a["env"].([]any); ok {
			env := map[string]string{}
			for _, v := range entries {
				key, value, hasEquals := strings.Cut(v.(string), "=")
				if _, dup := env[key]; dup || key == "" || !hasEquals || strings.ContainsRune(v.(string), 0) {
					return false
				}
				env[key] = value
			}
			a["env"] = env
		}
		if a["command"] != nil && (a["argv"] != nil || a["visible"] == true) {
			return false
		}
		if argv, ok := a["argv"].([]any); ok && argv[0] == "" {
			return false
		}
		return t.name == "pty_open" || a["command"] != nil || a["argv"] != nil
	case "audit_query":
		if a["host"] == nil {
			a["host"] = "local"
		}
	case "hosts_list", "tunnel_list", "tunnel_close":
		delete(a, "host")
	case "fs_read":
		return a["offset"] == nil || a["start_line"] == nil && a["end_line"] == nil
	case "fs_transfer":
		if h := a["host"]; h != nil {
			if a["to_host"] == nil {
				a["to_host"] = h
			} else if h != "local" && h != a["to_host"] {
				return false
			}
			delete(a, "host")
		}
	case "pty_io":
		if (a["rows"] == nil) != (a["cols"] == nil) {
			return false
		}
		if a["rows"] != nil {
			a["resize"] = object{"rows": a["rows"], "cols": a["cols"]}
			delete(a, "rows")
			delete(a, "cols")
		}
	case "gui_ocr":
		data, err := json.Marshal(a)
		_, ok := protocol.ParseGUIOCR(data)
		return err == nil && ok
	case "gui_capture":
		return (a["display"] == nil || a["window"] == nil) && (a["quality"] == nil || a["format"] == "jpeg")
	case "gui_wait":
		data, err := json.Marshal(a)
		_, ok := protocol.ParseGUIWait(data)
		return err == nil && ok
	case "gui_act":
		data, err := json.Marshal(a)
		_, ok := protocol.ParseGUIAction(data)
		return err == nil && ok
	}
	return true
}

func Serve(ctx context.Context, in io.ReadCloser, out io.Writer, version string, call CallFunc) error {
	return serve(ctx, in, out, version, call, full)
}

// ServeStatus exposes only the read-only host catalog over stdio.
func ServeStatus(ctx context.Context, in io.ReadCloser, out io.Writer, version string, call CallFunc) error {
	return serve(ctx, in, out, version, call, status)
}

// ServeLANFiles is for an explicitly enabled, running LAN controller only.
func ServeLANFiles(ctx context.Context, in io.ReadCloser, out io.Writer, version string, call CallFunc) error {
	return serve(ctx, in, out, version, call, lanFiles)
}

func ServeLANExec(ctx context.Context, in io.ReadCloser, out io.Writer, version string, call CallFunc) error {
	return serve(ctx, in, out, version, call, lanExec)
}

// Keep the standard command schema and normalization, without its local default.
var lanCommand = func() toolSpec {
	t := *lookup("exec")
	t.description = "Run one authorized command on a granted LAN peer. Check the node ID and user approval first. Never retry automatically."
	t.schema = maps.Clone(t.schema)
	props := maps.Clone(t.schema["properties"].(object))
	props["host"] = object{"type": "string", "minLength": 1, "maxLength": 128, "not": object{"const": "local"}, "description": "Required paired alias or node ID."}
	t.schema["properties"] = props
	t.schema["required"] = []string{"host"}
	return t
}()

var lanTransfer = func() toolSpec {
	t := *lookup("fs_transfer")
	t.description = "Transfer one granted file between local and a paired LAN host. Local paths are single names. Upload to an authorized absolute directory and use the returned random to_path. Download from an authorized absolute file path to a new local name. Verify bytes and sha256. No resume."
	props := object{}
	for _, key := range []string{"from_host", "from_path", "to_host", "to_path"} {
		props[key] = object{"type": "string", "minLength": 1}
	}
	t.schema = object{"type": "object", "properties": props, "required": []string{"from_host", "from_path", "to_host", "to_path"}, "additionalProperties": false}
	return t
}()

func (p profile) lookup(name string) *toolSpec {
	if p == lanExec && name == "exec" {
		return &lanCommand
	}
	if p == lanFiles && name == "fs_transfer" {
		return &lanTransfer
	}
	if p != full && !StatusAllowed(name) {
		return nil
	}
	return lookup(name)
}

func StatusAllowed(name string) bool {
	return name == "hosts_list" || name == "host_status"
}

func (s *server) callTool(ctx context.Context, name string, args object) object {
	data, _ := json.Marshal(args)
	reply, err := s.call(ctx, "mcp", name, data)
	if err != nil {
		content := []object{{"type": "text", "text": err.Error()}}
		if hint := protocol.GUIHint(err); hint != "" {
			content = append(content, object{"type": "text", "text": hint})
		} else if name == "gui_act" {
			guidance := actionGuidance(err)
			if guidance == "" && args["action"] == "activate" && err.Error() == "ERR_OUTCOME_UNKNOWN" {
				guidance = "激活结果不明，窗口或焦点可能已改变。停止输入，重新观察，勿重放。"
			}
			if guidance != "" {
				content = append(content, object{"type": "text", "text": guidance})
			}
		}
		return object{"isError": true, "content": content}
	}
	if name == "gui_capture" {
		var img struct {
			Mime string `json:"mime"`
			Data string `json:"data_base64"`
		}
		if json.Unmarshal(reply, &img) == nil && img.Data != "" {
			if img.Mime == "" {
				img.Mime = "image/png"
			}
			var meta map[string]json.RawMessage
			if err := json.Unmarshal(reply, &meta); err != nil {
				return object{"isError": true, "content": []object{{"type": "text", "text": "ERR_PARSE"}}}
			}
			delete(meta, "data_base64")
			info, _ := json.Marshal(meta)
			return object{"content": []object{{"type": "image", "mimeType": img.Mime, "data": img.Data}, {"type": "text", "text": string(info)}}}
		}
	}
	return object{"isError": false, "content": []object{{"type": "text", "text": string(reply)}}}
}
