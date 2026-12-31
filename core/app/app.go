// Package app assembles the v2 Octact node, CLI, MCP server, desktop shell, and updater.
package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"

	"octact/core/cmd/octact"
	"octact/core/internal/cli"
	"octact/core/internal/protocol"
	"octact/core/internal/statusdiag"
	"octact/core/internal/update"
	"octact/core/ports"
)

// Version is a canonical release tag only in a verified distribution.
var Version = "dev"

// Set by a clean, reproducible build when Go cannot identify the worktree.
var revision, modified = "unknown", "unknown"

func Run(p ports.Platform, args []string, stdout, stderr io.Writer) int {
	defer statusdiag.Drain()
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
		if ports.StatusOnly(host) {
			build.Methods = protocol.StatusMethods()
		}
		return octact.Run(build, args, stdout, stderr)
	}
	ctx, stop := signalContext(host)
	defer stop()
	if h, ok := host.(update.Host); ok {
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
	}
	return Execute(ctx, host, args, os.Stdin, stdout, stderr)
}

// GuardHelper gives out-of-process native UI helpers the same installation lifetime.
func GuardHelper(h update.Native) (io.Closer, error) { return update.Guard(h) }

func Execute(ctx context.Context, h ports.Host, args []string, in io.ReadCloser, out, diag io.Writer) int {
	usage := cli.Usage()
	if ports.StatusOnly(h) {
		usage = cli.StatusUsage()
	}
	if len(args) == 0 {
		fmt.Fprint(diag, usage)
		return 2
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		fmt.Fprint(out, usage)
		return 0
	}
	if err := runV2(ctx, h, args, in, out); err != nil {
		fmt.Fprintln(diag, err)
		if hint := protocol.GUIHint(err); hint != "" {
			fmt.Fprintln(diag, hint)
		}
		return 50
	}
	return 0
}

func signalContext(h ports.Host) (context.Context, context.CancelFunc) {
	signals := []os.Signal{os.Interrupt}
	if p, ok := h.(interface{ TerminationSignal() os.Signal }); ok {
		signals = append(signals, p.TerminationSignal())
	}
	return signal.NotifyContext(context.Background(), signals...)
}
