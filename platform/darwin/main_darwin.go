package main

import (
	"os"
	"runtime"

	"octact/core/app"
)

type platform struct{}

func (platform) Target() (string, string) { return runtime.GOOS, runtime.GOARCH }

func main() {
	os.Exit(app.Run(platform{}, os.Args[1:], os.Stdout, os.Stderr))
}
