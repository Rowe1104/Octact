// Package integrate edits only reviewed local stdio registration formats.
package integrate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
	p "octact/core/internal/protocol"
)

type object = p.Object

const (
	conflict p.Code = "ERR_REQUEST_CONFLICT"
	version  p.Code = "ERR_VERSION"
	denied   p.Code = "ERR_POLICY_PATH_DENIED"
	ioErr    p.Code = "ERR_IO"
	rollback p.Code = "ERR_ROLLBACK"
	limit           = 8 << 20
)

var paths = map[string]string{
	"claude-code": ".claude.json",
	"cursor":      ".cursor/mcp.json",
	"antigravity": ".gemini/config/mcp_config.json",
	"windsurf":    ".codeium/windsurf/mcp_config.json",
	"codex":       ".codex/config.toml",
}

func digestValue(v any) string {
	b, e := json.Marshal(v)
	if e != nil {
		return ""
	}
	return digest(b)
}

type document struct {
	raw     []byte
	key     string
	servers object
	root    object
}

func parse(client string, raw []byte) (document, error) {
	d := document{raw: raw, key: "mcpServers"}
	if !utf8.Valid(raw) || bytes.ContainsRune(raw, utf8.RuneError) || bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}) {
		return d, p.ErrEncoding
	}
	if client == "codex" {
		d.key = "mcp_servers"
		if _, e := toml.Decode(string(raw), &d.root); e != nil {
			return d, p.ErrParse
		}
	} else {
		var e error
		d.root, e = p.ParseStrictJSON(raw, limit)
		if e != nil {
			return d, e
		}
	}
	for _, k := range []string{"version", "schemaVersion", "configVersion"} {
		if v, ok := d.root[k]; ok && fmt.Sprint(v) != "1" {
			return d, version
		}
	}
	if v, ok := d.root[d.key]; ok {
		var valid bool
		d.servers, valid = v.(object)
		if !valid {
			return d, p.ErrParse
		}
		for name, value := range d.servers {
			if _, ok := value.(object); !ok {
				return d, p.ErrParse
			}
			if strings.EqualFold(name, "octact") && name != "octact" {
				return d, conflict
			}
		}
	}
	return d, nil
}

// Locate the closing brace with the JSON decoder. User whitespace, numeric
// spelling, key order and all unrelated values survive the normal round trip.
func (d document) insert(entry object) (int, []byte, error) {
	if d.key == "mcp_servers" {
		var buf bytes.Buffer
		buf.WriteString("\n[mcp_servers.octact]\n")
		if toml.NewEncoder(&buf).Encode(entry) != nil {
			return 0, nil, p.ErrEncoding
		}
		return len(d.raw), buf.Bytes(), nil
	}
	section := d.root
	end := len(bytes.TrimSpace(d.raw)) + len(d.raw) - len(bytes.TrimLeft(d.raw, " \r\n\t")) - 1
	value := object{d.key: object{"octact": entry}}
	if d.servers != nil {
		section = d.servers
		value = object{"octact": entry}
		dec := json.NewDecoder(bytes.NewReader(d.raw))
		_, _ = dec.Token()
		for dec.More() {
			name, e := dec.Token()
			if e != nil {
				return 0, nil, p.ErrParse
			}
			var v json.RawMessage
			if dec.Decode(&v) != nil {
				return 0, nil, p.ErrParse
			}
			if name == d.key {
				end = int(dec.InputOffset()) - 1
				break
			}
		}
	}
	encoded, _ := json.Marshal(value)
	fragment := encoded[1 : len(encoded)-1]
	if len(section) > 0 {
		fragment = append([]byte{','}, fragment...)
	}
	return end, fragment, nil
}

func (d document) remove(m metadata) ([]byte, error) {
	// Identical insertions can be removed byte-for-byte even if unrelated
	// settings were edited elsewhere. Re-parse to guard the matched location.
	fragment := []byte(m.Fragment)
	if len(fragment) > 0 && bytes.Count(d.raw, fragment) == 1 {
		next := bytes.Replace(d.raw, fragment, nil, 1)
		if doc, e := parse(m.Client, next); e == nil {
			if _, ok := doc.servers["octact"]; !ok {
				return next, nil
			}
		}
	}
	if d.key == "mcp_servers" {
		return nil, conflict
	}
	delete(d.servers, "octact")
	if m.CreatedSection && len(d.servers) == 0 {
		delete(d.root, d.key)
	}
	return json.MarshalIndent(d.root, "", "  ")
}
