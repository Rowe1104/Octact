package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

var (
	errConfig   = errors.New("ERR_INVALID_CONFIG")
	errConflict = errors.New("ERR_MCP_CONFLICT")
)

// Keep source lines, values and parser messages out of the status response.
func syntaxLine(id string, raw []byte) int {
	if id == "codex" {
		var dst map[string]any
		var parse toml.ParseError
		if errors.As(toml.Unmarshal(raw, &dst), &parse) {
			if start := parse.Position.Start; start > 0 && start <= len(raw) {
				return 1 + bytes.Count(raw[:start], []byte{'\n'})
			}
			return parse.Position.Line
		}
	} else {
		var dst json.RawMessage
		var parse *json.SyntaxError
		if errors.As(json.Unmarshal(raw, &dst), &parse) && parse.Offset > 0 {
			return 1 + bytes.Count(raw[:parse.Offset-1], []byte{'\n'})
		}
	}
	return 0
}

func (m Manager) args() []string {
	if m.InstanceDir != "" {
		return []string{"mcp", "--instance-dir", m.InstanceDir}
	}
	return []string{"mcp"}
}

func (m Manager) argsAny() []any {
	raw := m.args()
	out := make([]any, len(raw))
	for i, v := range raw {
		out[i] = v
	}
	return out
}

func (m Manager) entry() map[string]any {
	return map[string]any{"command": m.Binary, "args": m.args()}
}
func (m Manager) toml() string {
	// JSON string escaping also produces a TOML basic string for executable paths.
	bin, _ := json.Marshal(m.Binary)
	args, _ := json.Marshal(m.args())
	return "[mcp_servers.octact]\ncommand = " + string(bin) + "\nargs = " + string(args) + "\n"
}

// Return the original bytes, an optional replacement and current install state.
// A nil replacement always means leave the file untouched.
func (m Manager) config(c Client, remove bool) ([]byte, []byte, bool, error) {
	raw, err := read(c.ConfigPath)
	if err != nil {
		return nil, nil, false, err
	}
	if raw == nil && remove {
		return nil, nil, false, nil
	}
	if !utf8.Valid(raw) {
		return nil, nil, false, errConfig
	}
	var next []byte
	var installed bool
	if c.ID == "codex" {
		next, installed, err = m.patchTOML(raw, remove)
	} else {
		next, installed, err = m.patchJSON(raw, remove)
	}
	return raw, next, installed, err
}

// Keep unknown settings as RawMessage so large IDs and nested data survive.
// Reject duplicate keys at both levels we edit.
func rawObject(data []byte) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	if data == nil {
		return out, nil
	}
	if !json.Valid(data) {
		return nil, errConfig
	}
	d := json.NewDecoder(bytes.NewReader(data))
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, errConfig
	}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return nil, errConfig
		}
		key := k.(string)
		if _, dup := out[key]; dup {
			return nil, errConfig
		}
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return nil, errConfig
		}
		out[key] = v
	}
	return out, nil
}

func (m Manager) patchJSON(data []byte, remove bool) ([]byte, bool, error) {
	root, err := rawObject(data)
	if err != nil {
		return nil, false, err
	}
	servers, err := rawObject(root["mcpServers"])
	if err != nil {
		return nil, false, err
	}
	prev, found := servers["octact"]
	var cfg struct {
		Command  string
		Args     []string
		Disabled bool
	}
	// A same-name entry is not evidence of ownership. Never overwrite or
	// remove a different instance, a disabled entry or an ambiguous object.
	if found {
		fields, err := rawObject(prev)
		if err != nil || m.statusOnly && len(fields) != 2 || json.Unmarshal(prev, &cfg) != nil || cfg.Command != m.Binary ||
			!reflect.DeepEqual(cfg.Args, m.args()) || cfg.Disabled || fields["command"] == nil ||
			fields["args"] == nil || fields["url"] != nil || fields["serverUrl"] != nil ||
			fields["disabled"] != nil && string(fields["disabled"]) != "false" {
			return nil, false, errConflict
		}
		for key := range fields {
			for _, reserved := range []string{"command", "args", "disabled", "url", "serverUrl"} {
				if key != reserved && strings.EqualFold(key, reserved) {
					return nil, false, errConflict
				}
			}
		}
	}
	installed := found
	if remove && !found || !remove && installed {
		return nil, installed, nil
	}
	if remove {
		delete(servers, "octact")
	} else {
		servers["octact"], _ = json.Marshal(m.entry())
	}
	root["mcpServers"], err = json.Marshal(servers)
	if err != nil {
		return nil, false, err
	}
	b, err := json.MarshalIndent(root, "", "  ")
	return append(b, '\n'), installed, err
}

func decodeTOML(data []byte) (map[string]any, error) {
	root := map[string]any{}
	if err := toml.Unmarshal(data, &root); err != nil {
		return nil, errConfig
	}
	return root, nil
}

func (m Manager) patchTOML(data []byte, remove bool) ([]byte, bool, error) {
	root, err := decodeTOML(data)
	if err != nil {
		return nil, false, err
	}
	servers, ok := root["mcp_servers"].(map[string]any)
	if !ok {
		if _, exists := root["mcp_servers"]; exists {
			return nil, false, errConfig
		}
		servers = map[string]any{}
		root["mcp_servers"] = servers
	}
	prev, found := servers["octact"]
	cfg, _ := prev.(map[string]any)
	enabled, explicit := cfg["enabled"]
	if found && (cfg["command"] != m.Binary || explicit && enabled != true || cfg["url"] != nil || !reflect.DeepEqual(cfg["args"], m.argsAny())) {
		return nil, false, errConflict
	}
	installed := found
	if remove && !found || !remove && installed {
		return nil, installed, nil
	}
	delete(servers, "octact")
	if !remove {
		servers["octact"] = map[string]any{"command": m.Binary, "args": m.argsAny()}
	}
	// Preserve comments and formatting for conventional table syntax. Never
	// trust text matching alone: parse the candidate and compare every value.
	var candidate bytes.Buffer
	skipping := false
	for line := range strings.SplitAfterSeq(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			header, _, _ := strings.Cut(trimmed, "#")
			skipping = found && strings.TrimSpace(header) == "[mcp_servers.octact]"
		}
		if !skipping || strings.HasPrefix(trimmed, "#") {
			candidate.WriteString(line)
		}
	}
	if !remove {
		if candidate.Len() > 0 && !bytes.HasSuffix(candidate.Bytes(), []byte("\n")) {
			candidate.WriteByte('\n')
		}
		candidate.WriteString(m.toml())
	}
	if len(servers) == 0 {
		delete(root, "mcp_servers")
	}
	if check, e := decodeTOML(candidate.Bytes()); e == nil && reflect.DeepEqual(check, root) {
		return append([]byte{}, candidate.Bytes()...), installed, nil
	}
	// Inline, quoted or dotted forms need structural editing.
	candidate.Reset()
	if toml.NewEncoder(&candidate).Encode(root) != nil {
		return nil, false, errConfig
	}
	check, err := decodeTOML(candidate.Bytes())
	if err != nil || !reflect.DeepEqual(check, root) {
		return nil, false, errConfig
	}
	return append([]byte{}, candidate.Bytes()...), installed, nil
}
