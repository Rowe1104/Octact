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
		if dep == "github.com/hashicorp/yamux" && p.ImportPath != "octact/core/internal/transport" {
			return fmt.Errorf("yamux in %s", p.ImportPath)
		}
		if dep == "net" && p.ImportPath == "octact/core/internal/transport" {
			continue
		}
		switch dep {
		case "C", "syscall", "unsafe", "plugin", "os/exec", "net", "net/http":
			if strings.HasPrefix(p.ImportPath, "octact/") {
				return fmt.Errorf("%s imports %s", p.ImportPath, dep)
			}
		}
		if !strings.HasPrefix(dep, "octact/") {
			continue
		}
		// Project edges are explicit. New runtime layers require their own rules.
		allowed := false
		switch p.ImportPath {
		case "octact/platform/windows", "octact/platform/linux", "octact/platform/darwin":
			allowed = dep == "octact/core/app" || dep == "octact/core/ports"
		case "octact/core/app":
			allowed = dep == "octact/core/cmd/octact" || dep == "octact/core/ports"
		case "octact/core/cmd/octact":
			allowed = dep == "octact/core/internal/protocol"
		case "octact/core/internal/transport":
			allowed = dep == "octact/core/internal/protocol" || dep == "octact/core/internal/identity"
		case "octact/core/internal/protocol":
			allowed = dep == "octact/docs/architecture"
		}
		if !allowed {
			return fmt.Errorf("forbidden import %s -> %s", p.ImportPath, dep)
		}
	}
	network := p.ImportPath == "octact/core/internal/transport" || p.ImportPath == "octact/core/internal/identity" || p.ImportPath == "github.com/hashicorp/yamux"
	for _, dep := range p.Deps {
		if strings.HasPrefix(dep, "octact/platform/") || strings.HasPrefix(dep, "golang.org/x/sys/") || dep == "runtime/cgo" || dep == "net" && !network || dep == "net/http" || dep == "os/exec" {
			return fmt.Errorf("%s depends on %s", p.ImportPath, dep)
		}
	}
	return nil
}

func TestForbiddenImports(t *testing.T) {
	for _, bad := range []pkg{
		{ImportPath: "octact/core/internal/identity", Imports: []string{"net"}},
		{ImportPath: "octact/core/internal/identity", Imports: []string{"github.com/hashicorp/yamux"}},
		{ImportPath: "octact/core/internal/protocol", Deps: []string{"net"}},
		{ImportPath: "octact/core/internal/transport", Deps: []string{"net/http"}},
		{ImportPath: "octact/core/app", Deps: []string{"net"}},
		{ImportPath: "other", Deps: []string{"net"}},
		{ImportPath: "octact/core/cmd/octact", Imports: []string{"octact/core/internal/providers"}},
		{ImportPath: "octact/core/internal/providers", Imports: []string{"octact/core/cmd/octact"}},
		{ImportPath: "octact/core/app", Imports: []string{"syscall"}},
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
