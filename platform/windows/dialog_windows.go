package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"octact/core/app"
)

func wideText(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

func box(owner uintptr, body string, flags uintptr) uintptr {
	return win("MessageBoxW", owner, uintptr(unsafe.Pointer(wideText(body))), uintptr(unsafe.Pointer(wideText("Octact"))), flags)
}

func launchWorkbench() int {
	s := &webSurface{answers: make(chan string, 16)}
	s.StartupStage("session")
	dir, e := app.DesktopDir()
	if e == nil && !defaultDesktop() {
		e = fmt.Errorf("ERR_DESKTOP_LOCKED")
	}
	if e == nil && (platform{}).Desktop() != "windows" {
		e = fmt.Errorf("ERR_HEADLESS_DISPLAY")
	}
	if e == nil {
		s.StartupStage("environment")
		for _, v := range os.Environ() {
			if strings.HasPrefix(strings.ToUpper(v), "WEBVIEW2_") {
				e = fmt.Errorf("ERR_AUTH_FAILED · WebView2 环境覆盖")
				break
			}
		}
	}
	if e == nil {
		s.StartupStage("loader-verify")
		exe, err := os.Executable()
		if err != nil {
			e = err
		} else {
			s.resources = filepath.Join(filepath.Dir(exe), "resources", "runtime")
			_, e = app.VerifiedResource(filepath.Join(s.resources, "WebView2Loader.dll"), app.NativeHash)
		}
	}
	if e == nil {
		s.StartupStage("resources")
		s.profile = filepath.Join(dir, "webview")
		e = app.Desktop(platform{}, s, dir, s.resources)
	}
	if e != nil {
		box(0, fmt.Sprintf("工作台启动失败 · %s\nOctactStage %s\n请检查 WebView2 与实例目录权限。", e, s.stage.Load()), 0x10)
		return 50
	}
	return 0
}
