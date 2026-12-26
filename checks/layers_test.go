package checks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type pkg struct {
	ImportPath, Dir         string
	GoFiles                 []string
	Standard                bool
	Imports, Deps, CgoFiles []string
}

// Only the OS-specific network port may import net. Darwin's untyped
// TIOCPTYGNAME is the sole additional unsafe call site.
func fileImport(p pkg, dep, allowed string) bool {
	if p.Dir == "" {
		return false
	}
	found := false
	for _, name := range p.GoFiles {
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(p.Dir, name), nil, parser.ImportsOnly)
		if err != nil {
			return false
		}
		for _, spec := range file.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return false
			}
			if dep == path {
				if name != allowed {
					return false
				}
				found = true
			}
		}
	}
	return found
}

func forbidden(p pkg) error {
	if p.Standard {
		return nil
	}
	if len(p.CgoFiles) > 0 {
		return fmt.Errorf("cgo in %s", p.ImportPath)
	}
	native := p.ImportPath == "octact/platform/windows" || p.ImportPath == "octact/platform/linux" || p.ImportPath == "octact/platform/darwin"
	unix := p.ImportPath == "octact/platform/linux" || p.ImportPath == "octact/platform/darwin"
	for _, dep := range p.Imports {
		if native && dep == "net" && fileImport(p, dep, "tunnel_"+filepath.Base(p.ImportPath)+".go") {
			continue
		}
		if p.ImportPath == "octact/platform/darwin" && dep == "unsafe" && fileImport(p, dep, "pty_darwin.go") {
			continue
		}
		if native && dep == "syscall" || p.ImportPath == "octact/platform/windows" && dep == "unsafe" {
			continue
		}
		if strings.HasPrefix(dep, "golang.org/x/sys/") && (!unix || dep != "golang.org/x/sys/unix") {
			return fmt.Errorf("%s imports %s", p.ImportPath, dep)
		}
		switch dep {
		case "C", "syscall", "unsafe", "plugin", "os/exec", "net", "net/http":
			if strings.HasPrefix(p.ImportPath, "octact/") {
				return fmt.Errorf("%s imports %s", p.ImportPath, dep)
			}
		}
		if strings.HasPrefix(p.ImportPath, "octact/core/internal/providers/") && strings.Contains(strings.Split(dep, "/")[0], ".") {
			return fmt.Errorf("external provider import %s -> %s", p.ImportPath, dep)
		}
		if !strings.HasPrefix(dep, "octact/") {
			continue
		}
		// Project edges are explicit. New runtime layers require their own rules.
		allowed := false
		switch p.ImportPath {
		case "octact/platform/windows", "octact/platform/linux", "octact/platform/darwin":
			allowed = dep == "octact/core/app" || dep == "octact/core/ports"
		case "octact/core/internal/providers/procprov", "octact/core/internal/providers/ptyprov", "octact/core/internal/providers/tunnelprov":
			allowed = dep == "octact/core/internal/protocol" || dep == "octact/core/internal/policy" || dep == "octact/core/internal/latch" || dep == "octact/core/internal/pathguard" || dep == "octact/core/ports"
		case "octact/core/app":
			allowed = dep == "octact/core/cmd/octact" || dep == "octact/core/ports"
		case "octact/core/internal/requests", "octact/core/internal/latch", "octact/core/internal/pathguard":
			allowed = dep == "octact/core/internal/protocol" || dep == "octact/core/ports"
		case "octact/core/cmd/octact", "octact/core/internal/audit":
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
		if strings.HasPrefix(dep, "octact/platform/") || (strings.HasPrefix(dep, "golang.org/x/sys/") && !(unix && dep == "golang.org/x/sys/unix")) || dep == "runtime/cgo" || (dep == "net" && !native) || dep == "os/exec" {
			return fmt.Errorf("%s depends on %s", p.ImportPath, dep)
		}
	}
	return nil
}

func TestForbiddenImports(t *testing.T) {
	for _, provider := range []string{"procprov", "ptyprov", "tunnelprov"} {
		for _, dep := range []string{"net", "os/exec", "unsafe", "syscall", "octact/core/app", "octact/platform/windows", "octact/core/internal/providers/procprov", "example.org/external", "octact/core/internal/requests", "octact/core/internal/audit"} {
			if forbidden(pkg{ImportPath: "octact/core/internal/providers/" + provider, Imports: []string{dep}}) == nil {
				t.Error(provider, dep)
			}
		}
	}
	for _, bad := range []pkg{
		{ImportPath: "octact/platform/darwin", Imports: []string{"unsafe"}},
		{ImportPath: "octact/platform/linux", Imports: []string{"net"}},
		{ImportPath: "octact/core/internal/pathguard", Imports: []string{"syscall"}},
		{ImportPath: "octact/core/internal/pathguard", Imports: []string{"unsafe"}},
		{ImportPath: "octact/core/internal/pathguard", Deps: []string{"golang.org/x/sys/unix"}},
		{ImportPath: "octact/core/internal/audit", Imports: []string{"octact/core/internal/latch"}},
		{ImportPath: "octact/core/internal/latch", Imports: []string{"octact/core/internal/audit"}},
		{ImportPath: "octact/core/internal/requests", Imports: []string{"octact/core/internal/latch"}},
		{ImportPath: "octact/core/ports", Imports: []string{"octact/core/internal/pathguard"}},
		{ImportPath: "octact/platform/windows", Imports: []string{"golang.org/x/sys/windows"}},
		{ImportPath: "octact/platform/windows", Imports: []string{"net"}},
		{ImportPath: "octact/platform/linux", Imports: []string{"unsafe"}},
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
				cmd := exec.CommandContext(t.Context(), "go", "list", "-mod=readonly", "-deps", "-json=ImportPath,Dir,GoFiles,Standard,Imports,Deps,CgoFiles", "./core/...", target)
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

func TestNetworkFileBoundary(t *testing.T) {
	dir := t.TempDir()
	p := pkg{ImportPath: "octact/platform/linux", Dir: dir, Imports: []string{"net"}}
	for _, name := range []string{"tunnel_linux.go", "process_linux.go"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("package main\nimport \"net\"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		p.GoFiles = append(p.GoFiles, name)
		if (forbidden(p) == nil) != (name == "tunnel_linux.go") {
			t.Fatal(name)
		}
	}
}
