package main

import (
	"os"
	"runtime"

	"octact/core/app"
)

type platform struct{ startup *webSurface }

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
