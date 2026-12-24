package checks

import (
	"bytes"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v4"
)

func file(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Check the repository fixture only. No deployment paths, ACLs or live policy.
func sample(data []byte, schema *jsonschema.Schema) (map[string]any, error) {
	if len(data) > 64<<10 || !utf8.Valid(data) || bytes.ContainsRune(data, utf8.RuneError) {
		return nil, errors.New("invalid policy text")
	}
	loader, err := yaml.NewLoader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := loader.Load(&root); err != nil {
		return nil, err
	}
	if err := loader.Load(&yaml.Node{}); err != io.EOF || !plain(&root) {
		return nil, errors.New("expected one plain YAML document")
	}
	var value map[string]any
	if err := yaml.Load(data, &value, yaml.WithUniqueKeys()); err != nil {
		return nil, err
	}
	return value, schema.Validate(value)
}

func plain(n *yaml.Node) bool {
	if n.Anchor != "" || n.Kind == yaml.AliasNode || n.Style&yaml.TaggedStyle != 0 || n.ShortTag() == "!!merge" {
		return false
	}
	for _, child := range n.Content {
		if !plain(child) {
			return false
		}
	}
	return true
}

func TestPolicySample(t *testing.T) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(file(t, "../docs/architecture/policy.schema.json")))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.UseLoader(jsonschema.SchemeURLLoader{})
	if err := c.AddResource("urn:octact:policy", doc); err != nil {
		t.Fatal(err)
	}
	schema, err := c.Compile("urn:octact:policy")
	if err != nil {
		t.Fatal(err)
	}
	raw := file(t, "../examples/policy.example.yaml")
	value, err := sample(raw, schema)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]any{
		"server.enabled": false, "server.listen": "127.0.0.1:7680", "server.private_networks_only": true,
		"server.allow_public": false, "default_scopes": []any{"readonly"}, "local_scopes": []any{"readonly"},
		"inbound_max_scopes": []any{"readonly"}, "outbound_targets": []any{}, "fs.allowed_read_roots": []any{},
		"fs.allowed_write_roots": []any{}, "exec.allowed_programs": []any{}, "exec.allow_shell": false,
		"exec.allow_pty": false, "gui.allow_input": false, "doctor.allowed_endpoints": []any{},
		"tunnel.allowed_destinations": []any{}, "audit.enabled": true,
	} {
		var got any = value
		for _, key := range strings.Split(path, ".") {
			got = got.(map[string]any)[key]
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("unsafe default %s: %v", path, got)
		}
	}
	for _, change := range [][2]string{
		{"version: 1", "version: 2"}, {"version: 1", "version: 1\nversion: 1"},
		{"version: 1", "version: !!int 1"}, {"version: 1", "version: &v 1"},
		{"server:", "extra: true\nserver:"}, {"enabled: false", "enabled: 'false'"},
		{"allow_public: false", "allow_public: true"}, {"**/*.db\"", "**/*.txt\""},
		{"default_scopes: [readonly]", "default_scopes: [exec]"},
		{"max_files: 10", "max_files: 10\n---\nversion: 1"},
	} {
		bad := bytes.Replace(raw, []byte(change[0]), []byte(change[1]), 1)
		if _, err := sample(bad, schema); err == nil {
			t.Error("accepted", change)
		}
	}
}
