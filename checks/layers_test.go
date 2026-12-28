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
	"slices"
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

// Only the OS-specific network port may import net.
func fileImport(p pkg, dep string, allowed ...string) bool {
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
				if !slices.Contains(allowed, name) {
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
	// The embedded WASM runtime uses its own platform adapters. This
	// exception does not permit native imports from Octact core packages.
	module := func(path string) bool { return p.ImportPath == path || strings.HasPrefix(p.ImportPath, path+"/") }
	if module("github.com/easytier/easytier/easytier-go") || module("github.com/metacubex/wazero") || p.ImportPath == "golang.org/x/sys/windows" {
		return nil
	}
	const easyTier = "github.com/easytier/easytier/easytier-go"
	unix := p.ImportPath == "octact/platform/linux"
	native := unix || p.ImportPath == "octact/platform/windows" || p.ImportPath == "octact/platform/internal/uds"
	for _, dep := range p.Imports {
		if (unix || p.ImportPath == "octact/platform/windows") && dep == "net" && fileImport(p, dep, "tunnel_"+filepath.Base(p.ImportPath)+".go") {
			continue
		}
		if native && dep == "syscall" || p.ImportPath == "octact/platform/windows" && dep == "unsafe" {
			continue
		}
		if strings.HasPrefix(dep, "golang.org/x/sys/") && (!unix || dep != "golang.org/x/sys/unix") {
			return fmt.Errorf("%s imports %s", p.ImportPath, dep)
		}
		if dep == "github.com/BurntSushi/toml" && p.ImportPath != "octact/core/internal/integrate" {
			return fmt.Errorf("TOML outside integrator %s", p.ImportPath)
		}
		if (dep == easyTier || strings.HasPrefix(dep, easyTier+"/")) && p.ImportPath != "octact/core/internal/transport" {
			return fmt.Errorf("EasyTier outside transport: %s", p.ImportPath)
		}
		if dep == "github.com/hashicorp/yamux" && p.ImportPath != "octact/core/internal/transport" {
			return fmt.Errorf("yamux in %s", p.ImportPath)
		}
		if (dep == "net" || dep == "net/http") && (p.ImportPath == "octact/core/internal/node" || p.ImportPath == "octact/core/internal/localapi") {
			continue
		}
		if dep == "net" && p.ImportPath == "octact/core/internal/config" {
			continue
		}
		if dep == "net" && p.ImportPath == "octact/core/internal/transport" {
			continue
		}
		if dep == "net/http" && p.ImportPath == "octact/core/internal/update" && fileImport(p, dep, "github.go", "command.go") {
			continue
		}
		switch dep {
		case "C", "plugin", "os/exec", "net", "net/http":
			if strings.HasPrefix(p.ImportPath, "octact/") {
				return fmt.Errorf("%s imports %s", p.ImportPath, dep)
			}
		case "syscall", "unsafe":
			if strings.HasPrefix(p.ImportPath, "octact/") {
				return fmt.Errorf("%s imports %s", p.ImportPath, dep)
			}
		}
		if provider, ok := strings.CutPrefix(p.ImportPath, "octact/core/internal/providers/"); ok && strings.Contains(strings.Split(dep, "/")[0], ".") {
			syncText := provider == "syncprov" && (dep == "golang.org/x/text/cases" || dep == "golang.org/x/text/unicode/norm")
			guiText := provider == "guiprov" && dep == "golang.org/x/text/unicode/norm"
			if !syncText && !guiText {
				return fmt.Errorf("external provider import %s -> %s", p.ImportPath, dep)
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
		case "octact/platform/windows", "octact/platform/linux":
			allowed = dep == "octact/core/app" || dep == "octact/core/ports" || unix && dep == "octact/platform/internal/uds"
		case "octact/platform/internal/uds":
			allowed = dep == "octact/core/ports"
		case "octact/core/internal/providers/procprov", "octact/core/internal/providers/ptyprov", "octact/core/internal/providers/tunnelprov":
			allowed = dep == "octact/core/internal/protocol" || dep == "octact/core/internal/policy" || dep == "octact/core/internal/latch" || dep == "octact/core/internal/pathguard" || dep == "octact/core/ports"
		case "octact/core/internal/node":
			allowed = dep == "octact/core/internal/audit" || dep == "octact/core/internal/config" || dep == "octact/core/internal/localapi"
		case "octact/core/internal/config":
			allowed = dep == "octact/core/ports"
		case "octact/core/internal/localapi":
			allowed = dep == "octact/core/ports" || dep == "octact/core/internal/config"
		case "octact/core/app":
			switch dep {
			case "octact/core/internal/node", "octact/core/internal/config", "octact/core/internal/localapi":
				allowed = true
			case "octact/core/internal/update":
				allowed = true
			case "octact/core/internal/integrate", "octact/core/cmd/octact", "octact/core/ports", "octact/core/internal/ipc", "octact/core/internal/runtime", "octact/core/internal/cli", "octact/core/internal/mcp", "octact/core/internal/protocol":
				allowed = true
			}
		case "octact/core/internal/runtime":
			switch dep {
			case "octact/core/ports", "octact/core/internal/cli", "octact/core/internal/ipc", "octact/core/internal/identity", "octact/core/internal/transport", "octact/core/internal/audit", "octact/core/internal/latch", "octact/core/internal/pathguard", "octact/core/internal/policy", "octact/core/internal/requests", "octact/core/internal/protocol", "octact/core/internal/providers/execprov", "octact/core/internal/providers/logprov", "octact/core/internal/providers/guiprov", "octact/core/internal/providers/syncprov", "octact/core/internal/providers/procprov", "octact/core/internal/providers/ptyprov", "octact/core/internal/providers/tunnelprov":
				allowed = true
			}
		case "octact/core/internal/providers/guiprov", "octact/core/internal/providers/execprov", "octact/core/internal/providers/logprov":
			allowed = dep == "octact/core/internal/protocol" || dep == "octact/core/internal/policy" || dep == "octact/core/internal/latch" || dep == "octact/core/internal/pathguard" || dep == "octact/core/ports"
		case "octact/core/internal/providers/syncprov":
			switch dep {
			case "octact/core/internal/protocol", "octact/core/internal/policy", "octact/core/internal/latch", "octact/core/internal/pathguard", "octact/core/ports":
				allowed = true
			}
		case "octact/core/internal/requests", "octact/core/internal/latch", "octact/core/internal/pathguard":
			allowed = dep == "octact/core/internal/protocol" || dep == "octact/core/ports"
		case "octact/core/internal/cli", "octact/core/internal/mcp", "octact/core/cmd/octact", "octact/core/internal/audit":
			allowed = dep == "octact/core/internal/protocol"
		case "octact/core/internal/integrate":
			allowed = dep == "octact/core/ports" || dep == "octact/core/internal/protocol"
		case "octact/core/internal/transport":
			allowed = dep == "octact/core/internal/protocol" || dep == "octact/core/internal/identity" || dep == "octact/core/ports"
		case "octact/core/internal/protocol":
			allowed = dep == "octact/docs/architecture"
		case "octact/core/internal/policy":
			allowed = dep == "octact/docs/architecture" || dep == "octact/core/internal/protocol"
		case "octact/core/internal/ipc":
			allowed = dep == "octact/core/internal/protocol" || dep == "octact/core/ports"
		}
		if !allowed {
			return fmt.Errorf("forbidden import %s -> %s", p.ImportPath, dep)
		}
	}
	updater := p.ImportPath == "octact/core/internal/update" || (native || p.ImportPath == "octact/core/app") && slices.Contains(p.Deps, "octact/core/internal/update")
	inventory := p.ImportPath == "octact/core/internal/node" || p.ImportPath == "octact/core/internal/localapi" || (native || p.ImportPath == "octact/core/app") && slices.Contains(p.Deps, "octact/core/internal/node")
	network := inventory || p.ImportPath == "octact/core/internal/config" || updater || p.ImportPath == "octact/core/internal/transport" || p.ImportPath == "octact/core/internal/identity" || p.ImportPath == "github.com/hashicorp/yamux"
	for _, dep := range p.Deps {
		if dep == "octact/core/internal/transport" && (native || p.ImportPath == "octact/core/app" || p.ImportPath == "octact/core/internal/runtime") {
			network = true
		}
	}
	for _, dep := range p.Deps {
		if slices.Contains(p.Deps, easyTier) && (dep == "golang.org/x/sys/cpu" || dep == "golang.org/x/sys/windows" || dep == "golang.org/x/sys/unix") {
			continue
		}
		if strings.HasPrefix(dep, "octact/platform/") && !(unix && dep == "octact/platform/internal/uds") || (strings.HasPrefix(dep, "golang.org/x/sys/") && !(unix && dep == "golang.org/x/sys/unix")) || dep == "runtime/cgo" || dep == "net" && !network || dep == "net/http" && !inventory && !updater || dep == "os/exec" {
			return fmt.Errorf("%s depends on %s", p.ImportPath, dep)
		}
	}
	return nil
}

func TestProviderLayers(t *testing.T) {
	for _, p := range []string{"execprov", "logprov", "guiprov"} {
		name := "octact/core/internal/providers/" + p
		for _, dep := range []string{"octact/core/internal/cli", "octact/core/internal/mcp", "octact/core/cmd/octact", "octact/platform/windows", "octact/core/internal/providers/other", "octact/core/internal/requests", "os/exec", "syscall", "net", "net/http", "golang.org/x/sys/unix", "golang.org/x/text/cases"} {
			if forbidden(pkg{ImportPath: name, Imports: []string{dep}}) == nil {
				t.Error(name, dep)
			}
		}
	}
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
	for _, dep := range []string{"octact/core/internal/cli", "octact/core/internal/mcp", "octact/core/cmd/octact", "octact/platform/windows", "octact/core/internal/requests", "os/exec", "net", "go.yaml.in/yaml/v4", "golang.org/x/sys/unix"} {
		if forbidden(pkg{ImportPath: "octact/core/internal/providers/syncprov", Imports: []string{dep}}) == nil {
			t.Error(dep)
		}
	}
	for _, provider := range []string{"procprov", "ptyprov", "tunnelprov"} {
		for _, dep := range []string{"net", "os/exec", "unsafe", "syscall", "octact/core/app", "octact/platform/windows", "octact/core/internal/providers/procprov", "example.org/external", "octact/core/internal/requests", "octact/core/internal/audit"} {
			if forbidden(pkg{ImportPath: "octact/core/internal/providers/" + provider, Imports: []string{dep}}) == nil {
				t.Error(provider, dep)
			}
		}
	}
	for _, bad := range []pkg{
		{ImportPath: "octact/core/internal/node", Imports: []string{"octact/platform/windows"}},
		{ImportPath: "octact/core/internal/config", Deps: []string{"octact/platform/linux"}},
		{ImportPath: "octact/core/internal/node", Imports: []string{"golang.org/x/sys/windows"}},
		{ImportPath: "octact/core/internal/node", Imports: []string{"github.com/easytier/easytier/easytier-go"}},
		{ImportPath: "octact/core/internal/mcp", Imports: []string{"octact/core/internal/integrate"}},
		{ImportPath: "octact/core/internal/runtime", Imports: []string{"octact/core/internal/integrate"}},
		{ImportPath: "octact/core/internal/transport", Imports: []string{"octact/core/internal/integrate"}},
		{ImportPath: "octact/core/internal/integrate", Imports: []string{"octact/core/internal/transport"}},
		{ImportPath: "octact/core/internal/ipc", Imports: []string{"github.com/BurntSushi/toml"}},
		{ImportPath: "octact/platform/other", Imports: []string{"unsafe"}},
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

		{ImportPath: "octact/core/internal/cli", Imports: []string{"github.com/modelcontextprotocol/go-sdk/mcp"}},
		{ImportPath: "octact/core/internal/mcp", Imports: []string{"github.com/modelcontextprotocol/go-sdk/mcpfake"}},
		{ImportPath: "octact/core/internal/mcp", Imports: []string{"octact/core/internal/cli"}},
		{ImportPath: "octact/core/internal/cli", Imports: []string{"octact/core/internal/mcp"}},
		{ImportPath: "octact/core/internal/identity", Imports: []string{"net"}},
		{ImportPath: "octact/core/internal/identity", Imports: []string{"github.com/hashicorp/yamux"}},
		{ImportPath: "octact/core/internal/protocol", Deps: []string{"net"}},
		{ImportPath: "octact/core/internal/transport", Deps: []string{"net/http"}},
		{ImportPath: "octact/core/app", Deps: []string{"net"}},
		{ImportPath: "other", Deps: []string{"net"}},
		{ImportPath: "octact/core/cmd/octact", Imports: []string{"octact/core/internal/providers"}},
		{ImportPath: "octact/core/internal/providers", Imports: []string{"octact/core/cmd/octact"}},
		{ImportPath: "octact/core/app", Imports: []string{"syscall"}},
		{ImportPath: "octact/core/internal/policy", Imports: []string{"octact/core/app"}},
		{ImportPath: "octact/core/internal/requests", Imports: []string{"octact/core/internal/providers"}},
		{ImportPath: "octact/core/internal/protocol", Imports: []string{"octact/core/internal/policy"}},
		{ImportPath: "octact/core/internal/protocol", Deps: []string{"bridge", "octact/platform/windows"}},
		{ImportPath: "octact/core/internal/ipc", Imports: []string{"syscall"}},
		{ImportPath: "octact/core/internal/ipc", Imports: []string{"unsafe"}},
		{ImportPath: "octact/core/internal/ipc", Imports: []string{"net"}},
		{ImportPath: "octact/core/internal/ipc", Imports: []string{"octact/core/app"}},
		{ImportPath: "octact/core/internal/ipc", Imports: []string{"octact/core/internal/policy"}},
		{ImportPath: "octact/core/internal/ipc", Imports: []string{"octact/platform/windows"}},
		{ImportPath: "octact/core/ports", Imports: []string{"octact/core/internal/ipc"}},
		{ImportPath: "octact/core/ports", Imports: []string{"syscall"}},
		{ImportPath: "octact/core/internal/protocol", Imports: []string{"octact/core/internal/ipc"}},
		{ImportPath: "octact/platform/windows", Imports: []string{"net"}},
		{ImportPath: "octact/platform/windows", Imports: []string{"octact/core/internal/ipc"}},
		{ImportPath: "octact/platform/windows", Imports: []string{"octact/platform/linux"}},
		{ImportPath: "octact/platform/windows", Imports: []string{"octact/platform/internal/uds"}},
		{ImportPath: "octact/platform/other", Imports: []string{"syscall"}},
		{ImportPath: "octact/platform/internal/uds", Imports: []string{"octact/core/app"}},
		{ImportPath: "octact/core/internal/ipc", Deps: []string{"octact/platform/internal/uds"}},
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
	for _, osName := range []string{"windows", "linux"} {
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

func TestRetiredTargets(t *testing.T) {
	for _, name := range []string{"platform/darwin", "packaging/darwin", "packaging/macos_capture.swift", "core/internal/transport/overlay_disabled.go", ".github/workflows/retry.yml", ".github/ci/retry.py", ".github/ci/test_retry.py"} {
		if _, err := os.Lstat(filepath.Join("..", name)); !os.IsNotExist(err) {
			t.Errorf("retired asset %s", name)
		}
	}
}
