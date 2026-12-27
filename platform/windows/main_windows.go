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
	if len(os.Args) == 2 && (os.Args[1] == "gui-helper" || os.Args[1] == "indicator-host") {
		lock, e := app.GuardHelper(platform{})
		if e != nil {
			return 50
		}
		defer lock.Close()
	}
	if len(os.Args) == 2 && os.Args[1] == "gui-helper" {
		if runGUI() != nil {
			return 30
		}
		return 0
	}
	if len(os.Args) == 2 && os.Args[1] == "indicator-host" {
		if e := runIndicator(); e != nil {
			if stage, ok := e.(indicatorExit); ok {
				return int(stage)
			}
			return 30
		}
		return 0
	}
	if app.DesktopHash != "" && len(os.Args) > 1 && os.Args[1] == "desktop" {
		os.Args = append(os.Args[:1], os.Args[2:]...)
		return launchWorkbench()
	}
	return app.Run(platform{}, os.Args[1:], os.Stdout, os.Stderr)
}
