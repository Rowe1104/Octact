// Package app assembles the user-mode node and its local clients.
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"time"

	"octact/core/internal/cli"
	"octact/core/internal/integrate"
	"octact/core/internal/mcp"
	"octact/core/internal/protocol"
	node "octact/core/internal/runtime"
	"octact/core/internal/update"
	"runtime"
	"runtime/debug"

	"octact/core/cmd/octact"
	"octact/core/ports"
)

// Version is a canonical release tag only in a verified distribution.
var Version = "dev"

// Set by a clean, reproducible build when Go cannot identify the worktree.
var revision, modified = "unknown", "unknown"

func Run(p ports.Platform, args []string, stdout, stderr io.Writer) int {
	system, arch := p.Target()
	build := octact.Build{Version: Version, OS: system, Architecture: arch, Go: runtime.Version(), Revision: revision, Modified: modified}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				build.Revision = s.Value
			case "vcs.modified":
				build.Modified = s.Value
			}
		}
	}
	host, ok := p.(ports.Host)
	if !ok {
		return octact.Run(build, args, stdout, stderr)
	}
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version") {
		build.Methods = protocol.RuntimeMethods()
		return octact.Run(build, args, stdout, stderr)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	h, ok := host.(update.Host)
	if !ok {
		fmt.Fprintln(stderr, "ERR_UNAVAILABLE")
		return 50
	}
	if len(args) != 0 && args[0] == "update" {
		if DesktopHash != "" || NativeHash != "" {
			return update.Desktop(ctx, h, Version, args[1:], stdout, stderr)
		}
		return update.Run(ctx, h, Version, args[1:], stdout, stderr)
	}
	lock, err := update.Guard(h)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 50
	}
	defer lock.Close()
	return Execute(ctx, host, args, os.Stdin, stdout, stderr)
}

// GuardHelper gives out-of-process native UI helpers the same installation
// lifetime as the daemon. They enter before the ordinary command dispatcher.
func GuardHelper(h update.Native) (io.Closer, error) { return update.Guard(h) }

func Execute(ctx context.Context, h ports.Host, args []string, in io.ReadCloser, out, diag io.Writer) int {
	if handled, err := inventory(ctx, h, args, in, out); handled {
		if err != nil {
			fmt.Fprintln(diag, err)
			return 50
		}
		return 0
	}
	cfg := node.Config{Host: h, Name: "node", Version: Version}
	fail := func(e error) int {
		env, n := protocol.FailureEnvelope(e, "")
		if slices.Contains(args, "--json") {
			_ = json.NewEncoder(out).Encode(env)
		} else {
			_, _ = diag.Write([]byte("Octact unavailable or invalid arguments\n"))
		}
		return n
	}
	var cmd []string
	for n := 0; n < len(args); n++ {
		switch args[n] {
		case "--":
			cmd = append(cmd, args[n:]...)
			n = len(args)
		case "--instance-dir":
			if cfg.Dir != "" || n+1 == len(args) {
				return fail(protocol.ErrParams)
			}
			n++
			cfg.Dir = args[n]
			if !filepath.IsAbs(cfg.Dir) {
				return fail(protocol.ErrParams)
			}
		default:
			cmd = append(cmd, args[n])
		}
	}
	if len(cmd) > 0 && cmd[0] == "integrate" {
		if cfg.Dir != "" {
			return fail(protocol.ErrParams)
		}
		return cli.Run(ctx, cmd, cli.Options{Stdin: in, Stdout: out, Stderr: diag, Integrate: func(ctx context.Context, client, mode string) (protocol.Object, error) {
			return integrate.Run(ctx, h, client, mode)
		}})
	}
	if cfg.Dir == "" {
		base, e := os.UserConfigDir()
		if e != nil {
			return fail(cli.ErrUnavailable)
		}
		cfg.Dir = filepath.Join(base, "Octact", "default")
	}
	if len(cmd) > 0 && cmd[0] == "daemon" {
		named := false
		for n := 1; n < len(cmd); n++ {
			switch cmd[n] {
			case "--indicator":
				if cfg.Headless || cfg.ShowIndicator {
					return fail(protocol.ErrParams)
				}
				cfg.ShowIndicator = true
			case "--advertise":
				if n+1 == len(cmd) || len(cfg.Advertise) == 3 || !protocol.ValidPrivateHostPort(cmd[n+1]) || slices.Contains(cfg.Advertise, cmd[n+1]) {
					return fail(protocol.ErrParams)
				}
				n++
				cfg.Advertise = append(cfg.Advertise, cmd[n])
			case "--headless":
				if cfg.Headless || cfg.ShowIndicator {
					return fail(protocol.ErrParams)
				}
				cfg.Headless = true
			case "--name":
				if named || n+1 == len(cmd) {
					return fail(protocol.ErrParams)
				}
				named = true
				n++
				cfg.Name = cmd[n]
			default:
				return fail(protocol.ErrParams)
			}
		}
		if e := node.Serve(ctx, cfg); e != nil {
			return fail(e)
		}
		return 0
	}
	isMCP := len(cmd) == 1 && cmd[0] == "mcp"
	b, e := node.NewClient(cfg, isMCP)
	if e != nil {
		return fail(e)
	}
	return cli.Run(ctx, cmd, cli.Options{Backend: b, TTY: h, Stdin: in, Stdout: out, Stderr: diag, Now: time.Now, RunMCP: func(ctx context.Context) error { return mcp.Serve(ctx, in, out, Version, b) }})
}
