package checks

import (
	"bytes"
	"debug/elf"
	"encoding/json"
	"fmt"
	"go/build"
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
	ImportPath, Dir, Name   string
	GoFiles                 []string
	Standard                bool
	Imports, Deps, CgoFiles []string
}

const experimentalCLI = "octact/platform/darwin"

var darwinFiles = []string{"files_darwin.go", "main_darwin.go", "network_darwin.go", "state_darwin.go"}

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

var retiredPrefixes = []string{
	"octact/core/internal/latch",
	"octact/core/internal/policy",
	"octact/core/internal/pathguard",
	"octact/core/internal/requests",
	"octact/core/internal/runtime",
	"octact/core/internal/ipc",
	experimentalCLI,
}

func isRetired(path string) bool {
	for _, prefix := range retiredPrefixes {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

func inModule(dep, root string) bool {
	return dep == root || strings.HasPrefix(dep, root+"/")
}

func forbidden(p pkg) error {
	if p.Standard {
		return nil
	}
	// Only this executable is exempt. Importing it, depending on it or
	// adding a subpackage remains forbidden on every target.
	darwin := p.ImportPath == experimentalCLI && p.Name == "main" && slices.Equal(p.GoFiles, darwinFiles)
	if isRetired(p.ImportPath) && !darwin {
		return fmt.Errorf("retired package %s", p.ImportPath)
	}
	if len(p.CgoFiles) > 0 {
		return fmt.Errorf("cgo in %s", p.ImportPath)
	}
	// The embedded EasyTier WASM runtime uses its own platform adapters.
	module := func(path string) bool { return inModule(p.ImportPath, path) }
	if module("github.com/easytier/easytier/easytier-go") || module("github.com/metacubex/wazero") || module("github.com/quic-go/quic-go") || module("golang.org/x/net") || module("golang.org/x/crypto") || module("golang.org/x/sys") {
		return nil
	}
	const easyTier = "github.com/easytier/easytier/easytier-go"
	direct := p.ImportPath == "octact/core/internal/transport/direct"
	unix := p.ImportPath == "octact/platform/linux"
	native := unix || p.ImportPath == "octact/platform/windows" || p.ImportPath == "octact/platform/internal/uds"

	loginRegistry := p.ImportPath == "octact/platform/windows" && slices.Contains(p.Imports, "golang.org/x/sys/windows/registry") && fileImport(p, "golang.org/x/sys/windows/registry", "login_windows.go")
	for _, dep := range p.Imports {
		if isRetired(dep) {
			return fmt.Errorf("retired import %s -> %s", p.ImportPath, dep)
		}
		if darwin {
			switch dep {
			case "net":
				if fileImport(p, dep, "network_darwin.go") {
					continue
				}
			case "unsafe":
				if fileImport(p, dep, "state_darwin.go") {
					continue
				}
			case "syscall", "golang.org/x/sys/unix":
				continue
			}
			if strings.Contains(strings.SplitN(dep, "/", 2)[0], ".") {
				return fmt.Errorf("unexpected CLI module %s", dep)
			}
		}
		if native && dep == "syscall" || native && dep == "net" && fileImport(p, dep, "network_windows.go", "network_linux.go") || p.ImportPath == "octact/platform/windows" && dep == "golang.org/x/sys/windows" && fileImport(p, dep, "network_windows.go", "proxy_windows.go") || p.ImportPath == "octact/platform/windows" && dep == "unsafe" {
			continue
		}
		if dep == "golang.org/x/sys/windows/registry" && loginRegistry {
			continue
		}
		if strings.HasPrefix(dep, "golang.org/x/sys/") && (!unix || dep != "golang.org/x/sys/unix") {
			return fmt.Errorf("%s imports %s", p.ImportPath, dep)
		}
		if inModule(dep, easyTier) && p.ImportPath != "octact/core/internal/transport" {
			return fmt.Errorf("EasyTier outside transport: %s", p.ImportPath)
		}
		if (dep == "net" || dep == "net/http") && (direct || p.ImportPath == "octact/core/internal/node" || p.ImportPath == "octact/core/internal/localapi") {
			continue
		}
		if dep == "net" && p.ImportPath == "octact/core/ports" && fileImport(p, dep, "network.go") || dep == "net/http" && p.ImportPath == "octact/core/internal/transport" && fileImport(p, dep, "egress.go") {
			continue
		}
		if dep == "net" && (p.ImportPath == "octact/core/internal/config" || p.ImportPath == "octact/core/internal/transport") {
			continue
		}
		if dep == "net/http" && p.ImportPath == "octact/core/internal/update" && fileImport(p, dep, "github.go", "command.go", "release.go", "stream.go") {
			continue
		}
		switch dep {
		case "C", "plugin", "os/exec", "net", "net/http", "syscall", "unsafe":
			if strings.HasPrefix(p.ImportPath, "octact/") {
				return fmt.Errorf("%s imports %s", p.ImportPath, dep)
			}
		}
		if !strings.HasPrefix(dep, "octact/") {
			if (p.ImportPath == "octact/core/internal/cli" || p.ImportPath == "octact/core/internal/mcp") && strings.Contains(strings.SplitN(dep, "/", 2)[0], ".") {
				return fmt.Errorf("forbidden client import %s -> %s", p.ImportPath, dep)
			}
			continue
		}
		if dep == "octact/core/internal/statusdiag" {
			switch p.ImportPath {
			case "octact/core/app", "octact/core/internal/node", "octact/core/internal/transport", "octact/core/internal/audit", "octact/core/internal/mcp":
				continue
			}
		}
		allowed := false
		switch p.ImportPath {
		case experimentalCLI:
			allowed = dep == "octact/core/app" || dep == "octact/core/ports"
		case "octact/platform/windows", "octact/platform/linux":
			allowed = dep == "octact/core/app" || dep == "octact/core/ports" || unix && dep == "octact/platform/internal/uds"
		case "octact/platform/internal/uds":
			allowed = dep == "octact/core/ports"
		case "octact/core/internal/node":
			allowed = dep == "octact/core/internal/setup" || dep == "octact/core/internal/mcp" || dep == "octact/core/internal/audit" || dep == "octact/core/internal/config" || dep == "octact/core/internal/localapi" || dep == "octact/core/internal/protocol" || dep == "octact/core/internal/transport" || dep == "octact/core/ports"
		case "octact/core/internal/transport":
			allowed = dep == "octact/core/internal/config" || dep == "octact/core/internal/protocol" || dep == "octact/core/ports"
		case "octact/core/internal/transport/direct":
			allowed = dep == "octact/core/internal/config" || dep == "octact/core/internal/protocol"
		case "octact/core/internal/fileresume":
			allowed = dep == "octact/core/ports" && fileImport(p, dep, "sync2_store.go")
		case "octact/core/internal/config", "octact/core/internal/update":
			allowed = dep == "octact/core/ports"
		case "octact/core/internal/setup":
			allowed = dep == "octact/skills" || dep == "octact/core/internal/mcp"
		case "octact/core/internal/localapi":
			allowed = dep == "octact/core/internal/mcp" || dep == "octact/core/ports" || dep == "octact/core/internal/config"
		case "octact/core/app":
			switch dep {
			case "octact/core/internal/setup", "octact/core/internal/node", "octact/core/internal/config", "octact/core/internal/localapi", "octact/core/internal/update", "octact/core/cmd/octact", "octact/core/ports", "octact/core/internal/cli", "octact/core/internal/mcp", "octact/core/internal/protocol":
				allowed = true
			}
		case "octact/core/internal/cli", "octact/core/internal/mcp", "octact/core/cmd/octact":
			allowed = dep == "octact/core/internal/protocol"
		}
		if !allowed {
			return fmt.Errorf("forbidden import %s -> %s", p.ImportPath, dep)
		}
	}

	launcher := native || darwin || p.ImportPath == "octact/core/app"
	updater := p.ImportPath == "octact/core/internal/update" || launcher && slices.Contains(p.Deps, "octact/core/internal/update")
	nodeTree := p.ImportPath == "octact/core/internal/node" || p.ImportPath == "octact/core/internal/localapi" || launcher && slices.Contains(p.Deps, "octact/core/internal/node")
	network := p.ImportPath == "octact/core/ports" || slices.Contains(p.Deps, "octact/core/ports") || nodeTree || p.ImportPath == "octact/core/internal/transport" || p.ImportPath == "octact/core/internal/config" || updater
	for _, dep := range p.Deps {
		if direct && (inModule(dep, easyTier) || inModule(dep, "github.com/metacubex/wazero")) {
			return fmt.Errorf("direct status depends on %s", dep)
		}
		if direct && (dep == "net" || dep == "net/http") {
			continue
		}
		if isRetired(dep) {
			return fmt.Errorf("%s depends on retired %s", p.ImportPath, dep)
		}
		if dep == "golang.org/x/sys/windows/registry" && loginRegistry {
			continue
		}
		// Only transitive platform adapters. Direct OS imports are checked above.
		if (slices.Contains(p.Deps, easyTier) || nodeTree && slices.Contains(p.Deps, "github.com/quic-go/quic-go") || direct && slices.Contains(p.Imports, "github.com/quic-go/quic-go")) &&
			(dep == "golang.org/x/sys/cpu" || !darwin && dep == "golang.org/x/sys/windows" || dep == "golang.org/x/sys/unix") {
			continue
		}
		if strings.HasPrefix(dep, "octact/platform/") && !(unix && dep == "octact/platform/internal/uds") ||
			(strings.HasPrefix(dep, "golang.org/x/sys/") && !((unix || darwin) && dep == "golang.org/x/sys/unix")) ||
			dep == "runtime/cgo" || dep == "net" && !network || dep == "net/http" && !nodeTree && !updater && !(p.ImportPath == "octact/core/internal/transport" && fileImport(p, dep, "egress.go")) || dep == "os/exec" {
			return fmt.Errorf("%s depends on %s", p.ImportPath, dep)
		}
	}
	return nil
}

func TestForbiddenImports(t *testing.T) {
	for _, bad := range []pkg{
		{ImportPath: "octact/core/internal/transport/direct", Imports: []string{"octact/core/internal/transport"}},
		{ImportPath: "octact/core/internal/transport/direct", Deps: []string{"github.com/easytier/easytier/easytier-go/platform"}},
		{ImportPath: "octact/core/internal/transport/direct", Deps: []string{"github.com/metacubex/wazero"}},
		{ImportPath: "octact/core/internal/transport/direct", Imports: []string{"golang.org/x/sys/unix"}},
		{ImportPath: "octact/core/internal/node", Imports: []string{"octact/core/internal/transport/direct"}},
		{ImportPath: experimentalCLI, Name: "helper", GoFiles: darwinFiles},
		{ImportPath: experimentalCLI, Name: "main", GoFiles: []string{"desktop_darwin.go"}},
		{ImportPath: experimentalCLI + "/desktop", Name: "main", GoFiles: darwinFiles},
		{ImportPath: "octact/core/internal/node", Imports: []string{experimentalCLI}},
		{ImportPath: "octact/platform/linux", Deps: []string{experimentalCLI}},
		{ImportPath: "octact/platform/windows", Imports: []string{experimentalCLI}},
		{ImportPath: "octact/core/ports", Imports: []string{"golang.org/x/sys/unix"}},
		{ImportPath: "octact/core/internal/statusdiag", Imports: []string{"net"}},
		{ImportPath: "octact/core/internal/statusdiag", Imports: []string{"octact/core/internal/node"}},
		{ImportPath: "octact/core/internal/setup", Imports: []string{"octact/core/internal/node"}},
		{ImportPath: "octact/core/internal/mcp", Imports: []string{"octact/core/internal/setup"}},
		{ImportPath: "octact/skills", Imports: []string{"octact/core/internal/cli"}},
		{ImportPath: "octact/core/internal/node", Imports: []string{"octact/platform/windows"}},
		{ImportPath: "octact/core/internal/node", Imports: []string{"octact/platform/linux"}},
		{ImportPath: "octact/core/internal/config", Deps: []string{"octact/platform/linux"}},
		{ImportPath: "octact/core/internal/node", Imports: []string{"golang.org/x/sys/windows"}},
		{ImportPath: "octact/core/internal/node", Imports: []string{"github.com/easytier/easytier/easytier-go"}},
		{ImportPath: "octact/core/internal/node", Imports: []string{"octact/core/internal/latch"}},
		{ImportPath: "octact/core/internal/node", Imports: []string{"octact/core/internal/policy"}},
		{ImportPath: "octact/core/internal/node", Imports: []string{"octact/core/internal/pathguard"}},
		{ImportPath: "octact/core/internal/node", Imports: []string{"octact/core/internal/requests"}},
		{ImportPath: "octact/core/internal/cli", Imports: []string{"octact/core/internal/mcp"}},
		{ImportPath: "octact/core/internal/mcp", Imports: []string{"octact/core/internal/cli"}},
		{ImportPath: "octact/core/internal/protocol", Deps: []string{"net"}},
		{ImportPath: "octact/core/internal/transport", Deps: []string{"net/http"}},
		{ImportPath: "octact/core/ports", Imports: []string{"syscall"}},
		{ImportPath: "octact/platform/windows", Imports: []string{"octact/platform/linux"}},
		{ImportPath: "octact/core/app", Imports: []string{"golang.org/x/sys/windows/registry"}},
		{ImportPath: "octact/platform/windows", Imports: []string{"golang.org/x/sys/windows/registry"}},
		{ImportPath: "octact/platform/windows", Deps: []string{"golang.org/x/sys/windows/registry"}},
		{ImportPath: "octact/platform/windows", Imports: []string{"octact/platform/internal/uds"}},
		{ImportPath: "octact/platform/linux", Imports: []string{"unsafe"}},
		{ImportPath: "bridge", CgoFiles: []string{"gui.go"}},
	} {
		if forbidden(bad) == nil {
			t.Errorf("expected forbidden: %+v", bad)
		}
	}
}

func TestExperimentalCLIBoundary(t *testing.T) {
	for _, target := range []struct{ os, arch string }{
		{"darwin", "amd64"}, {"ios", "arm64"}, {"linux", "arm64"}, {"windows", "arm64"},
	} {
		ctx := build.Default
		ctx.GOOS, ctx.GOARCH = target.os, target.arch
		for _, name := range darwinFiles {
			if match, err := ctx.MatchFile("../platform/darwin", name); err != nil || match {
				t.Errorf("%s/%s unexpectedly includes %s: %v", target.os, target.arch, name, err)
			}
		}
	}
	p := pkg{ImportPath: experimentalCLI, Name: "main", GoFiles: darwinFiles, Dir: t.TempDir()}
	for _, f := range darwinFiles {
		if err := os.WriteFile(filepath.Join(p.Dir, f), []byte("package main\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, dep := range []string{"net", "unsafe", "net/http", "os/exec", "golang.org/x/sys/windows", "example.org/desktop",
		"octact/platform/linux", "octact/platform/internal/uds", "octact/core/internal/node", "github.com/easytier/easytier/easytier-go"} {
		p.Imports = []string{dep}
		if err := os.WriteFile(filepath.Join(p.Dir, darwinFiles[0]), []byte("package main\nimport "+strconv.Quote(dep)+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if forbidden(p) == nil {
			t.Errorf("unexpected CLI dependency %s", dep)
		}
	}
	p.Imports = nil
	p.CgoFiles = []string{"bridge.go"}
	if forbidden(p) == nil {
		t.Error("unexpected cgo bridge")
	}
}

func TestLayers(t *testing.T) {
	testLayers(t, "")
	t.Run("octact_native", func(t *testing.T) { testLayers(t, "octact_native") })
}

func testLayers(t *testing.T, tags string) {
	for _, osName := range []string{"windows", "linux", "darwin"} {
		architectures := []string{"amd64", "arm64"}
		if osName == "darwin" {
			if tags != "" {
				continue
			}
			architectures = []string{"arm64"}
		}
		for _, arch := range architectures {
			t.Run(osName+"-"+arch, func(t *testing.T) {
				target := "octact/platform/" + osName
				cmd := exec.CommandContext(t.Context(), "go", "list", "-mod=readonly", "-tags="+tags, "-deps", "-json=ImportPath,Dir,Name,GoFiles,Standard,Imports,Deps,CgoFiles", "./core/...", target)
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
						const et = "github.com/easytier/easytier/easytier-go"
						if tags == "" && !slices.Contains(p.Deps, et) {
							t.Error("missing default EasyTier stack")
						}
						if tags == "octact_native" {
							for _, dep := range p.Deps {
								if inModule(dep, et) || inModule(dep, "github.com/metacubex/wazero") {
									t.Errorf("native launcher depends on %s", dep)
								}
							}
						}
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

func TestLinuxHeadlessStaticELF(t *testing.T) {
	testStaticELF(t, "")
	t.Run("octact_native", func(t *testing.T) { testStaticELF(t, "octact_native") })
}

func testStaticELF(t *testing.T, tags string) {
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run("linux-"+arch, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "octact-linux-"+arch)
			cmd := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-tags="+tags, "-o", out, "./platform/linux")
			cmd.Dir = ".."
			cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0", "GOPROXY=off")
			if msg, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("build linux/%s: %v: %s", arch, err, msg)
			}
			f, err := elf.Open(out)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if f.Class != elf.ELFCLASS64 {
				t.Fatalf("expected ELF64, got %v", f.Class)
			}
			for _, prog := range f.Progs {
				if prog.Type == elf.PT_INTERP || prog.Type == elf.PT_DYNAMIC {
					t.Fatalf("linux/%s binary is dynamically linked: found %v", arch, prog.Type)
				}
			}
			if libs, err := f.ImportedLibraries(); err == nil && len(libs) > 0 {
				t.Fatalf("linux/%s imported shared libraries: %v", arch, libs)
			}
		})
	}
}

func TestRetiredTargets(t *testing.T) {
	entries, err := os.ReadDir("../platform/darwin")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !slices.Contains(darwinFiles, entry.Name()) && entry.Name() != "host_darwin_test.go" {
			t.Errorf("unexpected Darwin asset: %s", entry.Name())
		}
	}
	retired := []string{
		"packaging/darwin",
		"packaging/macos_capture.swift",
		"packaging/windows_tray_probe.py",
		"packaging/windows_refusal.py",
		"examples/policy.example.yaml",
		"docs/architecture/policy.schema.json",
		"docs/architecture/policy.md",
		"docs/architecture/local-admin.md",
		"checks/policy_test.go",
		"core/internal/latch",
		"core/internal/policy",
		"core/internal/pathguard",
		"core/internal/requests",
		"core/internal/runtime",
		"core/internal/ipc",
		"core/app/indicator.go",
		"platform/windows/bar_windows.go",
		"platform/windows/pause_windows.go",
		"platform/windows/tray_windows.go",
	}
	for _, name := range retired {
		if _, err := os.Lstat(filepath.Join("..", name)); !os.IsNotExist(err) {
			t.Errorf("retired asset still exists: %s", name)
		}
	}
}

func TestDesktopLocaleContract(t *testing.T) {
	protocol, err := os.ReadFile("../docs/architecture/protocol-and-mcp.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, locale := range []string{"zh-CN", "en-US"} {
		args, err := json.Marshal(map[string]string{"locale": locale})
		if err != nil {
			t.Fatal(err)
		}
		for _, term := range []string{"locale:" + locale, string(args), "ai_install_prompt", "/v2/integration_status"} {
			if !bytes.Contains(protocol, []byte(term)) {
				t.Errorf("missing desktop locale contract %q", term)
			}
		}
	}
}
