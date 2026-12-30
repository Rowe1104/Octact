package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"octact/core/app"
	"octact/platform/internal/uds"
)

type platform struct{}

func (platform) Target() (string, string) { return runtime.GOOS, runtime.GOARCH }

func (platform) SystemLocale() string {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG", "LANGUAGE"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			if strings.HasPrefix(strings.ToLower(value), "zh") {
				return "zh-CN"
			}
			break
		}
	}
	return "en-US"
}

var desktop *uds.Surface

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
	return app.Desktop(platform{}, desktop, dir, filepath.Dir(path))
}

func main() {
	if app.DesktopHash != "" && len(os.Args) > 1 && os.Args[1] == "desktop" {
		if e := runDesktop(); e != nil {
			fmt.Fprintln(os.Stderr, e)
			if desktop != nil && (os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "") {
				message := "Failed to start the Octact workbench"
				if (platform{}).SystemLocale() == "zh-CN" {
					message = "Octact 工作台启动失败"
				}
				desktop.Prompt(context.Background(), "info", message+" · "+e.Error())
			}
			os.Exit(50)
		}
		return
	}
	os.Exit(app.Run(platform{}, os.Args[1:], os.Stdout, os.Stderr))
}

func (platform) TerminationSignal() os.Signal { return syscall.SIGTERM }
func (platform) InstanceBusy(err error) bool  { return errors.Is(err, syscall.EWOULDBLOCK) }
