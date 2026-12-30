package main

import (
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
				dir := filepath.Dir(exe)
				if filepath.Base(filepath.Dir(dir)) == "versions" && len(filepath.Base(dir)) == 64 {
					exe = filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(dir))), "octact-cli.exe")
				}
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
