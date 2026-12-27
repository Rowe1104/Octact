// Package policy checks local v1 policy bytes and business preconditions only.
// It never opens a deployment path, authenticates a caller or permits execution.
package policy

import (
	"bytes"
	"encoding/json"
	"io"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v4"
	"go.yaml.in/yaml/v4/plugin/loaderlimits"
	"octact/core/internal/protocol"
	"octact/docs/architecture"
)

const MaxBytes = 64 << 10

var schema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	const url = "urn:octact:policy"
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(architecture.PolicyV1()))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.UseLoader(jsonschema.SchemeURLLoader{})
	if err = c.AddResource(url, doc); err != nil {
		return nil, err
	}
	return c.Compile(url)
})

// Convert the syntax tree once. Do not resolve anchors, merges or typed YAML
// extensions. In particular 1.0 is not an integer policy literal.
func value(n *yaml.Node) (any, error) {
	if n.Anchor != "" || n.Tag == "!" || n.Style&yaml.TaggedStyle != 0 || len(n.Content) > 128 {
		return nil, protocol.ErrParams
	}
	switch n.Kind {
	case yaml.MappingNode:
		m := make(map[string]any)
		for i := 0; i < len(n.Content); i += 2 {
			key, err := value(n.Content[i])
			k, ok := key.(string)
			if err != nil || !ok || m[k] != nil {
				return nil, protocol.ErrParams
			}
			v, err := value(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			m[k] = v
		}
		return m, nil
	case yaml.SequenceNode:
		a := make([]any, len(n.Content))
		for i, c := range n.Content {
			v, err := value(c)
			if err != nil {
				return nil, err
			}
			a[i] = v
		}
		return a, nil
	case yaml.ScalarNode:
		switch n.Tag {
		case "!!str":
			if !utf8.ValidString(n.Value) || strings.ContainsRune(n.Value, utf8.RuneError) {
				return nil, protocol.ErrEncoding
			}
			if strings.IndexFunc(n.Value, unicode.IsControl) < 0 {
				return n.Value, nil
			}
		case "!!bool":
			switch strings.ToLower(n.Value) {
			case "true":
				return true, nil
			case "false":
				return false, nil
			}
		case "!!int":
			if v, err := strconv.Atoi(n.Value); err == nil && strconv.Itoa(v) == n.Value {
				return v, nil
			}
		}
	}
	return nil, protocol.ErrParams
}

// Parse accepts one complete document. The platform loader must bound reads
// to MaxBytes+1 and verify file identity, ownership and ACLs before publication.
func Parse(data []byte) (*Snapshot, error) {
	if len(data) > MaxBytes {
		return nil, protocol.ErrLimit
	}
	if !utf8.Valid(data) || bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) || bytes.ContainsRune(data, utf8.RuneError) {
		return nil, protocol.ErrEncoding
	}
	// YAML directives are stream metadata and do not survive in yaml.Node.
	for line := range bytes.Lines(data) {
		if line[0] == '%' {
			return nil, protocol.ErrParse
		}
	}
	loader, err := yaml.NewLoader(bytes.NewReader(data), yaml.WithPlugin(loaderlimits.New(loaderlimits.DepthValue(8), loaderlimits.AliasNone())))
	if err != nil {
		return nil, protocol.ErrParse
	}
	var doc yaml.Node
	if loader.Load(&doc) != nil || len(doc.Content) != 1 || loader.Load(&yaml.Node{}) != io.EOF {
		return nil, protocol.ErrParse
	}
	raw, err := value(doc.Content[0])
	if err != nil {
		return nil, err
	}
	s, err := schema()
	if err != nil {
		return nil, protocol.ErrInternal
	}
	if s.Validate(raw) != nil {
		return nil, protocol.ErrParams
	}
	// Decode only the schema-validated JSON types, without YAML coercions.
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, protocol.ErrInternal
	}
	var snap Snapshot
	snap.document = raw.(map[string]any)
	if json.Unmarshal(b, &snap.config) != nil {
		return nil, protocol.ErrInternal
	}
	if !snap.valid() {
		return nil, protocol.ErrParams
	}
	return &snap, nil
}

func validAddress(s string) bool {
	ep, err := netip.ParseAddrPort(s)
	if err != nil || ep.Port() == 0 || ep.Addr().Zone() != "" || !strings.HasSuffix(s, ":"+strconv.Itoa(int(ep.Port()))) {
		return false
	}
	ip := ep.Addr().Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip)
}

func (s *Snapshot) valid() bool {
	c := &s.config
	for _, list := range [][]string{c.Default, c.Inbound, c.Local} {
		if !validScopes(list) || (slices.Contains(list, "gui.input") && !c.GUI.Input) {
			return false
		}
	}
	for _, scope := range c.Default {
		if !slices.Contains(c.Inbound, scope) {
			return false
		}
	}
	if slices.Contains(c.Targets, "local") || !validAddress(c.Server.Listen) {
		return false
	}
	for _, list := range [][]string{c.Doctor.Endpoints, c.Tunnel.Destinations} {
		for _, ep := range list {
			if !validAddress(ep) {
				return false
			}
		}
	}
	for _, list := range [][]string{c.FS.Read, c.FS.Write, c.Exec.Programs} {
		for _, path := range list {
			if !validPath(path, false) {
				return false
			}
		}
	}
	for _, glob := range c.FS.Globs {
		if !validPath(glob, true) {
			return false
		}
	}
	for _, pattern := range c.Exec.Patterns {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return false
		}
		s.denied = append(s.denied, re)
	}
	return true
}

func validScopes(list []string) bool {
	if len(list) > 6 || (len(list) > 0 && !slices.Contains(list, "readonly")) {
		return false
	}
	for i, scope := range list {
		if slices.Contains(list[:i], scope) {
			return false
		}
		switch scope {
		case "readonly", "exec", "sync", "gui.inspect", "tunnel":
		case "gui.input":
			if !slices.Contains(list, "gui.inspect") {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// Lexical checks only. Matching roots requires the target OS and pinned handles.
func validPath(path string, glob bool) bool {
	if !glob {
		switch {
		case strings.HasPrefix(path, "/"):
			path = path[1:]
		case len(path) >= 3 && (path[0] >= 'A' && path[0] <= 'Z' || path[0] >= 'a' && path[0] <= 'z') && path[1] == ':' && (path[2] == '/' || path[2] == '\\'):
			path = strings.ReplaceAll(path[3:], "\\", "/")
		default:
			return false
		}
	}
	for part := range strings.SplitSeq(path, "/") {
		if part == "" || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.ContainsAny(part, "\\:<>\"|?") {
			return false
		}
		if strings.Contains(part, "*") && (!glob || (strings.Contains(part, "**") && part != "**")) {
			return false
		}
		name, _, _ := strings.Cut(part, ".")
		name = strings.ToUpper(strings.TrimRight(name, " "))
		switch name {
		case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
			return false
		}
		if (strings.HasPrefix(name, "COM") || strings.HasPrefix(name, "LPT")) && len(name) > 3 && utf8.RuneCountInString(name[3:]) == 1 && strings.Contains("123456789¹²³", name[3:]) {
			return false
		}
	}
	return true
}

// SetTarget changes one outbound route without changing the paired book.
func SetTarget(data []byte, alias string, enable bool) ([]byte, error) {
	s, e := Parse(data)
	if e != nil {
		return nil, e
	}
	targets := s.config.Targets
	if slices.Contains(targets, alias) == enable {
		return nil, ErrTarget
	}
	if enable {
		targets = append(targets, alias)
	} else {
		targets = slices.DeleteFunc(targets, func(a string) bool { return a == alias })
	}
	s.document["outbound_targets"] = targets
	raw, e := yaml.Marshal(s.document)
	if e != nil {
		return nil, e
	}
	_, e = Parse(raw)
	return raw, e
}

// Edit uses a detached, schema-validated document and revalidates its output.
func Edit(data []byte, listen *string, forget string) ([]byte, error) {
	s, err := Parse(data)
	if err != nil {
		return nil, err
	}
	if listen != nil {
		srv := s.document["server"].(map[string]any)
		srv["enabled"] = *listen != ""
		if *listen != "" {
			srv["listen"] = *listen
		}
	}
	if forget != "" {
		s.document["outbound_targets"] = slices.DeleteFunc(s.config.Targets, func(alias string) bool { return alias == forget })
	}
	raw, err := yaml.Marshal(s.document)
	if err != nil {
		return nil, err
	}
	_, err = Parse(raw)
	return raw, err
}
func (s *Snapshot) Scopes() (defaults, inbound, local, targets []string) {
	c := s.config
	return slices.Clone(c.Default), slices.Clone(c.Inbound), slices.Clone(c.Local), slices.Clone(c.Targets)
}
func (s *Snapshot) Audit() (int64, int, int) {
	a := s.config.Audit
	return int64(a.Bytes), a.Files, a.Days
}
