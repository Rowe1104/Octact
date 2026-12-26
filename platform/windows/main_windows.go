package main

import (
	"os"
	"runtime"

	"octact/core/app"
)

type platform struct{}

func (platform) Target() (string, string) { return runtime.GOOS, runtime.GOARCH }

func main() {
	perMonitor()
	if len(os.Args) == 2 && os.Args[1] == "gui-helper" {
		if runGUI() != nil {
			os.Exit(30)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "indicator-host" {
		if runIndicator() != nil {
			os.Exit(30)
		}
		return
	}
	os.Exit(app.Run(platform{}, os.Args[1:], os.Stdout, os.Stderr))
}
