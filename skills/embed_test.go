package skills

import (
	"strings"
	"testing"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

func TestEmbeddedCatalog(t *testing.T) {
	want := map[string]bool{"octact-remote-ops": true, "octact-multi-host-dev": true, "octact-file-transfer": true, "octact-computer-use": true, "octact-setup": true}
	if len(All()) != 5 || len(StatusOnly()) != 1 || StatusOnly()[0].Name != "octact-lan-status" {
		t.Fatal("unexpected catalog scope")
	}
	want["octact-lan-status"] = true
	for _, s := range append(All(), StatusOnly()...) {
		if !want[s.Name] || !utf8.ValidString(s.Content) || strings.ContainsAny(s.Content, "\r\ufeff\ufffd") || s.Title == "" || s.Description == "" {
			t.Fatalf("invalid skill %s", s.Name)
		}
		delete(want, s.Name)
		parts := strings.SplitN(s.Content, "---\n", 3)
		var meta map[string]string
		if len(parts) != 3 || parts[0] != "" || yaml.Unmarshal([]byte(parts[1]), &meta) != nil || len(meta) != 2 || meta["name"] != s.Name || meta["description"] != s.Description {
			t.Fatalf("frontmatter %s", s.Name)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing %v", want)
	}
}
