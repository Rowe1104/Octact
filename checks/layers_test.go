package checks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

type pkg struct {
	ImportPath              string
	Standard                bool
	Imports, Deps, CgoFiles []string
}

func forbidden(p pkg) error {
	if p.Standard {
		return nil
	}
	if len(p.CgoFiles) > 0 {
		return fmt.Errorf("cgo in %s", p.ImportPath)
	}
	for _, dep := range p.Imports {
		switch dep {
		case "C", "syscall", "unsafe", "plugin", "os/exec", "net", "net/http":
			if strings.HasPrefix(p.ImportPath, "octact/") {
				return fmt.Errorf("%s imports %s", p.ImportPath, dep)
			}
		}
		if !strings.HasPrefix(dep, "octact/") {
			// Keep the ADR's SDK edge specific to MCP. Transitive checks still apply.
			if p.ImportPath == "octact/core/internal/mcp" && dep == "github.com/modelcontextprotocol/go-sdk/mcp" {
				continue
			}
			if (p.ImportPath == "octact/core/internal/cli" || p.ImportPath == "octact/core/internal/mcp") && strings.Contains(strings.SplitN(dep, "/", 2)[0], ".") {
				return fmt.Errorf("forbidden client import %s -> %s", p.ImportPath, dep)
			}
			continue
		}
		// Project edges are explicit. New runtime layers require their own rules.
		allowed := false
		switch p.ImportPath {
		case "octact/platform/windows", "octact/platform/linux", "octact/platform/darwin":
			allowed = dep == "octact/core/app" || dep == "octact/core/ports"
		case "octact/core/app":
			allowed = dep == "octact/core/cmd/octact" || dep == "octact/core/ports"
		case "octact/core/internal/cli", "octact/core/internal/mcp", "octact/core/cmd/octact", "octact/core/internal/requests":
			allowed = dep == "octact/core/internal/protocol"
		case "octact/core/internal/protocol":
			allowed = dep == "octact/docs/architecture"
		case "octact/core/internal/policy":
			allowed = dep == "octact/docs/architecture" || dep == "octact/core/internal/protocol"
		}
		if !allowed {
			return fmt.Errorf("forbidden import %s -> %s", p.ImportPath, dep)
		}
	}
	for _, dep := range p.Deps {
		if strings.HasPrefix(dep, "octact/platform/") || strings.HasPrefix(dep, "golang.org/x/sys/") || dep == "runtime/cgo" || dep == "net" || dep == "os/exec" {
			return fmt.Errorf("%s depends on %s", p.ImportPath, dep)
		}
	}
	return nil
}

func TestForbiddenImports(t *testing.T) {
	for _, client := range []string{"octact/core/internal/cli", "octact/core/internal/mcp"} {
		for _, dep := range []string{"octact/core/internal/providers", "octact/platform/windows", "octact/core/internal/policy", "octact/core/internal/requests", "example.com/bridge"} {
			if forbidden(pkg{ImportPath: client, Imports: []string{dep}}) == nil {
				t.Errorf("%s allowed %s", client, dep)
			}
		}
		if err := forbidden(pkg{ImportPath: client, Imports: []string{"octact/core/internal/protocol"}}); err != nil {
			t.Error(err)
		}
	}
	if err := forbidden(pkg{ImportPath: "octact/core/internal/mcp", Imports: []string{"github.com/modelcontextprotocol/go-sdk/mcp"}}); err != nil {
		t.Error(err)
	}
	for _, bad := range []pkg{
		{ImportPath: "octact/core/internal/cli", Imports: []string{"github.com/modelcontextprotocol/go-sdk/mcp"}},
		{ImportPath: "octact/core/internal/mcp", Imports: []string{"github.com/modelcontextprotocol/go-sdk/mcpfake"}},
		{ImportPath: "octact/core/internal/mcp", Imports: []string{"octact/core/internal/cli"}},
		{ImportPath: "octact/core/internal/cli", Imports: []string{"octact/core/internal/mcp"}},
		{ImportPath: "octact/core/cmd/octact", Imports: []string{"octact/core/internal/providers"}},
		{ImportPath: "octact/core/internal/providers", Imports: []string{"octact/core/cmd/octact"}},
		{ImportPath: "octact/core/app", Imports: []string{"syscall"}},
		{ImportPath: "octact/core/internal/policy", Imports: []string{"octact/core/app"}},
		{ImportPath: "octact/core/internal/requests", Imports: []string{"octact/core/internal/providers"}},
		{ImportPath: "octact/core/internal/protocol", Imports: []string{"octact/core/internal/policy"}},
		{ImportPath: "octact/core/internal/protocol", Deps: []string{"bridge", "octact/platform/windows"}},
		{ImportPath: "bridge", Deps: []string{"golang.org/x/sys/unix"}},
		{ImportPath: "bridge", CgoFiles: []string{"gui.go"}},
	} {
		if forbidden(bad) == nil {
			t.Error(bad)
		}
	}
}

// Inspect production imports, excluding test-only dependencies and the
// standard library's own platform implementations.
func TestLayers(t *testing.T) {
	for _, osName := range []string{"windows", "linux", "darwin"} {
		for _, arch := range []string{"amd64", "arm64"} {
			t.Run(osName+"-"+arch, func(t *testing.T) {
				target := "octact/platform/" + osName
				cmd := exec.CommandContext(t.Context(), "go", "list", "-mod=readonly", "-deps", "-json=ImportPath,Standard,Imports,Deps,CgoFiles", "./core/...", target)
				cmd.Dir = ".."
				cmd.Env = append(os.Environ(), "GOOS="+osName, "GOARCH="+arch, "CGO_ENABLED=0", "GOPROXY=off")
				output, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("go list: %v: %s", err, output)
				}
				dec := json.NewDecoder(bytes.NewReader(output))
				found := false
				for dec.More() {
					var p pkg
					if err := dec.Decode(&p); err != nil {
						t.Fatal(err)
					}
					if err := forbidden(p); err != nil {
						t.Error(err)
					}
					if p.ImportPath == target {
						found = true
					}
				}
				if !found {
					t.Fatal("missing launcher")
				}
			})
		}
	}
}
