package main

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"

	"octact/core/app"
)

type platform struct{}

func (platform) Target() (string, string) { return runtime.GOOS, runtime.GOARCH }

func main() {
	perMonitor()
	os.Exit(runMain())
}

func runMain() int {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "desktop", "mcp", "serve":
			if exe, err := os.Executable(); err == nil {
				exe = (platform{}).ClientExecutable(exe)
				cleanRetiredCLI(exe)
			}
		}
	}
	if app.DesktopHash != "" && len(os.Args) > 1 && os.Args[1] == "desktop" {
		os.Args = append(os.Args[:1], os.Args[2:]...)
		return launchWorkbench()
	}
	return app.Run(platform{}, os.Args[1:], os.Stdout, os.Stderr)
}

func (platform) TerminationSignal() os.Signal { return syscall.SIGTERM }
func (platform) InstanceBusy(err error) bool  { return errors.Is(err, syscall.Errno(32)) }

// ClientExecutable returns the stable public path only for an installed,
// hash-addressed core. An old session must never configure a retired path.
func (platform) ClientExecutable(exe string) string {
	dir := filepath.Dir(exe)
	id, err := hex.DecodeString(filepath.Base(dir))
	versions := filepath.Dir(dir)
	resources := filepath.Dir(versions)
	if err != nil || len(id) != 32 || filepath.Base(exe) != "octact-cli.exe" || filepath.Base(versions) != "versions" || filepath.Base(resources) != "resources" {
		return exe
	}
	if _, err := os.Stat(filepath.Join(resources, "current.dat")); err != nil {
		return exe
	}
	return filepath.Join(filepath.Dir(resources), "octact-cli.exe")
}
