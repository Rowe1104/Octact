package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"octact/core/app"
)

func wideText(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

func box(owner uintptr, body string, flags uintptr) uintptr {
	return win("MessageBoxW", owner, uintptr(unsafe.Pointer(wideText(body))), uintptr(unsafe.Pointer(wideText("Octact · 本机确认"))), flags)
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
		exe, _ := os.Executable()
		s.StartupStage("loader-verify")
		_, e = app.VerifiedResource(filepath.Join(filepath.Dir(exe), "WebView2Loader.dll"), app.NativeHash)
	}
	if e == nil {
		s.StartupStage("resources")
		s.profile = filepath.Join(dir, "webview")
		exe, _ := os.Executable()
		e = app.Desktop(platform{startup: s}, s, dir, filepath.Dir(exe))
	}
	if e != nil {
		if stage := s.stage.Load(); stage == "indicator-watch" || stage == "indicator-registration-failed" {
			if failure := s.barFailure.Load(); failure != nil {
				s.stage.Store(failure)
			} else if progress := s.barProgress.Load(); progress != nil {
				s.stage.Store(progress)
			}
		}
		box(0, fmt.Sprintf("工作台启动失败 · %s\nOctactStage %s\n检查 WebView2、实例权限和独立急停组件。", e, s.stage.Load()), 0x10)
		return 50
	}
	return 0
}

func nativeWindow(class, title string, style, x, y, w, h, parent, id uintptr) uintptr {
	return win("CreateWindowExW", 0, uintptr(unsafe.Pointer(wideText(class))), uintptr(unsafe.Pointer(wideText(title))), style, x, y, w, h, parent, id, 0, 0)
}

func (s *webSurface) Prompt(ctx context.Context, kind, label string) (string, bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ctx.Err() != nil || !defaultDesktop() {
		return "", false
	}
	switch kind {
	case "confirm":
		return "", box(s.hwnd, label, 0x134) == 6 && ctx.Err() == nil && defaultDesktop()
	case "info":
		return "", box(s.hwnd, label, 0x40) == 1
	case "dismiss":
		if old := s.revealCancel.Swap(nil); old != nil {
			(*old)()
		}
		return "", true
	case "reveal":
		lifetime, end := context.WithTimeout(s.ctx, 5*time.Minute)
		if old := s.revealCancel.Swap(&end); old != nil {
			(*old)()
		}
		ready := make(chan bool, 1)
		go func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			defer end()
			nativeInput(lifetime, kind, label, ready)
		}()
		select {
		case ok := <-ready:
			return "", ok
		case <-ctx.Done():
			end()
			return "", false
		}
	default:
		return nativeInput(ctx, kind, label, nil)
	}
}

// A separate thread owns the sensitive edit control. It is never a child
// of the renderer. Acknowledge reveal only after the control is visible.
func nativeInput(ctx context.Context, kind, label string, ready chan bool) (string, bool) {
	return privateInput(ctx, kind, label, ready, copySelection)
}

// WM_COPY has no success result. Require an actual clipboard change made
// by this application before reporting success.
func copySelection(edit uintptr) bool {
	if !defaultDesktop() {
		return false
	}
	win("SendMessageW", edit, 0xb1, 0, ^uintptr(0))
	before := win("GetClipboardSequenceNumber")
	win("SendMessageW", edit, 0x301, 0, 0)
	return win("GetClipboardSequenceNumber") != before && windowPID(win("GetClipboardOwner")) == windowPID(edit) && win("IsClipboardFormatAvailable", 13) != 0
}

func privateInput(ctx context.Context, kind, label string, ready chan bool, copyNow func(uintptr) bool) (string, bool) {
	reveal := kind == "reveal"
	h := nativeWindow("STATIC", "Octact · 安全输入", 0x80c80000, 140, 160, 640, 268, 0, 0)
	if h == 0 {
		return "", false
	}
	defer win("DestroyWindow", h)
	prompt, value := "一次性邀请 · 5 分钟有效 · 仅通过可信渠道传递", label
	style := uintptr(0x50810844)
	if !reveal {
		prompt, value = label, ""
		style = 0x50810080
		if kind == "secret" {
			style |= 32
		}
	}
	header := nativeWindow("STATIC", prompt, 0x50000000, 18, 16, 590, 44, h, 0)
	input := nativeWindow("EDIT", value, style, 18, 66, 590, 88, h, 0)
	yes := nativeWindow("BUTTON", "确认", 0x50010001, 480, 176, 122, 36, h, 1)
	no := nativeWindow("BUTTON", "关闭", 0x50010000, 340, 176, 122, 36, h, 2)
	if input == 0 || yes == 0 || no == 0 || header == 0 {
		return "", false
	}
	if reveal {
		win("SetWindowTextW", yes, uintptr(unsafe.Pointer(wideText("复制邀请"))))
	}
	win("SendMessageW", input, 0xc5, 2048, 0)
	copyInvite := func() {
		feedback := "复制失败，请重试"
		if ctx.Err() == nil && copyNow(input) {
			feedback = "已复制邀请 · 仅通过可信渠道传递"
		}
		win("SetWindowTextW", header, uintptr(unsafe.Pointer(wideText(feedback))))
	}
	var done, ok bool
	restore := subclass(h, func(m nativeMessage) bool {
		if reveal && m.kind == 0x111 && m.lp == yes && m.wp>>16 == 0 {
			copyInvite()
			return true
		}
		if m.kind == 0x10 || m.kind == 0x111 && (m.lp == yes || m.lp == no) {
			done = true
			ok = m.kind == 0x111 && m.lp == yes
			return true
		}
		return false
	})
	if restore == nil {
		return "", false
	}
	defer restore()
	win("ShowWindow", h, 5)
	win("SetForegroundWindow", h)
	win("SetFocus", input)
	win("UpdateWindow", h)
	if reveal {
		win("SendMessageW", input, 0xb1, 0, ^uintptr(0))
		ready <- visible(h) && visible(input) && win("GetWindowTextLengthW", input) == uintptr(len(label))
	}
	for !done && ctx.Err() == nil && visible(h) {
		var msg nativeMessage
		if win("PeekMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1) == 0 {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if msg.kind == 256 && msg.wp == 9 {
			order := []uintptr{input, yes, no}
			step := 1
			if win("GetKeyState", 16)&0x8000 != 0 {
				step = 2
			}
			for i, item := range order {
				if win("GetFocus") == item {
					win("SetFocus", order[(i+step)%3])
					break
				}
			}
			continue
		}
		if msg.kind == 256 && msg.wp == 13 && win("GetFocus") == no {
			break
		}
		if reveal && msg.kind == 256 && msg.wp == 13 {
			if win("GetFocus") == yes {
				copyInvite()
			}
			continue
		}
		if msg.kind == 256 && (msg.wp == 13 || msg.wp == 27) {
			ok = msg.wp == 13
			break
		}
		win("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
		win("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
	}
	if reveal || !ok || ctx.Err() != nil || !defaultDesktop() {
		return "", false
	}
	var buffer [2049]uint16
	defer clear(buffer[:])
	win("GetWindowTextW", input, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	return syscall.UTF16ToString(buffer[:]), true
}
