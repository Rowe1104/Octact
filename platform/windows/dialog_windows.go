package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"octact/core/app"
)

func wideText(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

type uiLanguage uintptr

const (
	chinese uiLanguage = 0x0804
	english uiLanguage = 0x0409
)

func languageForID(id uintptr) uiLanguage {
	if id&0x3ff == 0x04 { // PRIMARYLANGID, including Traditional Chinese
		return chinese
	}
	return english
}

func systemLanguage() uiLanguage {
	id, _, _ := kernel.NewProc("GetUserDefaultUILanguage").Call()
	return languageForID(id)
}

func (platform) SystemLocale() string {
	return systemLanguage().text("zh-CN", "en-US")
}

func (lang uiLanguage) text(zh, en string) string {
	if lang == chinese {
		return zh
	}
	return en
}

func (lang uiLanguage) box(owner uintptr, title, body string, flags uintptr) uintptr {
	caption, text := wideText(title), wideText(body)
	if caption == nil || text == nil {
		return 0
	}
	return win("MessageBoxExW", owner, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(caption)), flags, uintptr(lang))
}

func (lang uiLanguage) startupFailure(err error, stage string) string {
	return fmt.Sprintf(lang.text("工作台启动失败 · %s\nOctactStage %s\n请检查 WebView2 与实例目录权限。",
		"Failed to start the workbench · %s\nOctactStage %s\nCheck WebView2 and the permissions on the instance directory."), err, stage)
}

// WatchStartup runs before single-instance activation and listener setup.
// Consume an already queued revocation synchronously: a delayed process
// must not wake an unrelated instance or publish a stale runtime. During
// WebView initialization cancellation uses the normal node shutdown path.
func (s *webSurface) WatchStartup(cancel context.CancelFunc) {
	h := s.startupPipe
	if h == 0 {
		return
	}
	f := os.NewFile(uintptr(h), "startup")
	receive := func() {
		defer f.Close()
		var b [1]byte
		if n, _ := f.Read(b[:]); n == 1 && b[0] == 1 {
			cancel()
		}
	}
	var available uint32
	ok, _, _ := kernel.NewProc("PeekNamedPipe").Call(uintptr(h), 0, 0, 0, uintptr(unsafe.Pointer(&available)), 0)
	if ok == 0 {
		f.Close()
		return
	}
	if available > 0 {
		receive()
		return
	}
	go receive()
}

func (s *webSurface) DesktopReady() {
	if readyHandle != 0 {
		kernel.NewProc("SetEvent").Call(readyHandle)
		syscall.CloseHandle(syscall.Handle(readyHandle))
	}
}

var readyHandle uintptr

func launchWorkbench() int {
	h, _ := strconv.ParseUint(os.Getenv("OCTACT_READY_HANDLE"), 10, 64)
	os.Unsetenv("OCTACT_READY_HANDLE")
	readyHandle = uintptr(h)
	s := &webSurface{}
	pipe, _ := strconv.ParseUint(os.Getenv("OCTACT_STARTUP_PIPE"), 10, 64)
	os.Unsetenv("OCTACT_STARTUP_PIPE")
	if pipe != 0 && h != 0 && pipe != h {
		handle := syscall.Handle(pipe)
		if typ, err := syscall.GetFileType(handle); err == nil && typ == syscall.FILE_TYPE_PIPE {
			syscall.SetHandleInformation(handle, syscall.HANDLE_FLAG_INHERIT, 0)
			s.startupPipe = handle
		}
	}
	s.tray.language.Store(uint32(systemLanguage()))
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
				e = fmt.Errorf("ERR_AUTH_FAILED · WebView2 %s", s.tray.lang().text("环境覆盖", "environment override"))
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
		if readyHandle != 0 {
			return 50
		}
		lang := s.tray.lang()
		lang.box(0, "Octact", lang.startupFailure(e, s.stage.Load().(string)), 0x10)
		return 50
	}
	return 0
}
