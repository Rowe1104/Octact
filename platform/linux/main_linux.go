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

var desktop *uds.Surface

func (platform) StartIndicator(ctx context.Context, id string) (ports.IndicatorCreds, ports.NativeIndicatorVerifier, <-chan struct{}, error) {
	if desktop == nil || desktop.Restricted || os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("XDG_SESSION_TYPE") != "x11" {
		return ports.IndicatorCreds{}, nil, nil, os.ErrPermission
	}
	return desktop.StartIndicator(ctx, id)
}

func runDesktop() error {
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	path := filepath.Join(filepath.Dir(exe), "workbench.py")
	if _, e = app.VerifiedResource(path, app.NativeHash); e != nil {
		return e
	}
	desktop = &uds.Surface{Exe: "/usr/bin/python3", Args: []string{"-I", "-B", path}}
	if len(os.Args) == 2 && os.Args[1] == "indicator-host" {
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
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return fmt.Errorf("ERR_HEADLESS_DISPLAY")
	}
	desktop.Restricted = os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("XDG_SESSION_TYPE") != "x11"
	if e = uds.Provision(platform{}, dir); e != nil {
		return fmt.Errorf("ERR_OS_PERMISSION_REQUIRED")
	}
	return app.Desktop(platform{}, desktop, dir, filepath.Dir(path))
}

func main() {
	if app.DesktopHash != "" && (len(os.Args) > 1 && (os.Args[1] == "desktop" || os.Args[1] == "indicator-host")) {
		if e := runDesktop(); e != nil {
			fmt.Fprintln(os.Stderr, e)
			if desktop != nil && (os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "") && (len(os.Args) < 2 || os.Args[1] != "indicator-host") {
				desktop.Prompt(context.Background(), "info", "Octact · "+e.Error())
			}
			os.Exit(50)
		}
		return
	}
	os.Exit(app.Run(platform{}, os.Args[1:], os.Stdout, os.Stderr))
}
