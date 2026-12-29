package main

import (
	"errors"
	"os"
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
	if app.DesktopHash != "" && len(os.Args) > 1 && os.Args[1] == "desktop" {
		os.Args = append(os.Args[:1], os.Args[2:]...)
		return launchWorkbench()
	}
	return app.Run(platform{}, os.Args[1:], os.Stdout, os.Stderr)
}

func (platform) TerminationSignal() os.Signal { return syscall.SIGTERM }
func (platform) InstanceBusy(err error) bool  { return errors.Is(err, syscall.Errno(32)) }
