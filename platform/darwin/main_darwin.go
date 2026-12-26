package main

import (
	"context"
	"fmt"
	"octact/core/ports"
	"octact/platform/internal/uds"
	"os"
	"path/filepath"
	"runtime"

	"octact/core/app"
)

type platform struct{}

func (platform) Target() (string, string) { return runtime.GOOS, runtime.GOARCH }

type workbench struct{ *uds.Surface }

func (workbench) StartupStage(name string) { fmt.Fprintln(os.Stdout, "OctactStage", name) }

var desktop *uds.Surface

func (platform) StartIndicator(ctx context.Context, id string) (ports.IndicatorCreds, ports.NativeIndicatorVerifier, <-chan struct{}, error) {
	return desktop.StartIndicator(ctx, id)
}

func runDesktop() error {
	fmt.Fprintln(os.Stderr, "OctactStage mac-start")
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	path := filepath.Join(filepath.Dir(exe), "..", "Resources", "OctactView")
	if _, e = app.VerifiedResource(path, app.NativeHash); e != nil {
		return e
	}
	desktop = &uds.Surface{Exe: path}
	if len(os.Args) == 2 && os.Args[1] == "indicator-host" {
		fmt.Fprintln(os.Stderr, "OctactStage indicator-launch")
		return app.IndicatorChild(platform{}, desktop)
	}
	if len(os.Args) > 1 && os.Args[1] == "desktop" {
		os.Args = append(os.Args[:1], os.Args[2:]...)
	}
	dir, e := app.DesktopDir()
	if e != nil {
		return e
	}
	desktop.Dir = dir
	if (platform{}).Desktop() == "headless" {
		return fmt.Errorf("ERR_HEADLESS_DISPLAY")
	}
	if e = uds.Provision(platform{}, dir); e != nil {
		return fmt.Errorf("ERR_OS_PERMISSION_REQUIRED")
	}
	fmt.Fprintln(os.Stderr, "OctactStage instance-prepared")
	return app.Desktop(platform{}, workbench{desktop}, dir, filepath.Dir(path))
}

func main() {
	if app.DesktopHash != "" && (len(os.Args) == 1 || os.Args[1] == "desktop" || len(os.Args) == 3 && os.Args[1] == "--instance-dir" || os.Args[1] == "indicator-host") {
		if e := runDesktop(); e != nil {
			fmt.Fprintln(os.Stderr, e)
			if desktop != nil && (platform{}).Desktop() != "headless" && (len(os.Args) < 2 || os.Args[1] != "indicator-host") {
				desktop.Prompt(context.Background(), "info", "Octact · "+e.Error())
			}
			os.Exit(50)
		}
		return
	}
	os.Exit(app.Run(platform{}, os.Args[1:], os.Stdout, os.Stderr))
}
