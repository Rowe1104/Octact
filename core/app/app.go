// Package app assembles the command without starting a daemon.
package app

import (
	"io"
	"runtime"
	"runtime/debug"

	"octact/core/cmd/octact"
	"octact/core/ports"
)

const Version = "0.1.0-dev"

// Set by a clean, reproducible build when Go cannot identify the worktree.
var revision, modified = "unknown", "unknown"

func Run(p ports.Platform, args []string, stdout, stderr io.Writer) int {
	os, arch := p.Target()
	build := octact.Build{Version: Version, OS: os, Architecture: arch, Go: runtime.Version(), Revision: revision, Modified: modified}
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
	return octact.Run(build, args, stdout, stderr)
}
