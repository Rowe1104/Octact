package main

import (
	"context"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"octact/core/app"
)

type windowHandler struct {
	previous uintptr
	handle   func(nativeMessage) bool
}

var handlers sync.Map
var intercept = syscall.NewCallback(func(h, kind, wp, lp uintptr) uintptr {
	v, ok := handlers.Load(h)
	if !ok {
		return win("DefWindowProcW", h, kind, wp, lp)
	}
	hook := v.(windowHandler)
	if hook.handle(nativeMessage{hwnd: h, kind: uint32(kind), wp: wp, lp: lp}) {
		return 0
	}
	return win("CallWindowProcW", hook.previous, h, kind, wp, lp)
})

// Catch both posted and synchronous notifications on the owning UI thread.
func subclass(h uintptr, handle func(nativeMessage) bool) func() {
	const wndProc = ^uintptr(3)
	old := win("SetWindowLongPtrW", h, wndProc, intercept)
	if old == 0 {
		return nil
	}
	handlers.Store(h, windowHandler{old, handle})
	return func() { win("SetWindowLongPtrW", h, wndProc, old); handlers.Delete(h) }
}

const trayEvent = 0x8001

// NOTIFYICONDATAW uses natural 8-byte alignment on Windows x64 and ARM64.
type trayIcon struct {
	Size                uint32
	HWND                uintptr
	ID, Flags, Callback uint32
	Icon                uintptr
	Tip                 [128]uint16
	State, Mask         uint32
	Info                [256]uint16
	Version             uint32
	Title               [64]uint16
	InfoFlags           uint32
	GUID                [16]byte
	Balloon             uintptr
}

const (
	nimAdd        = 0
	nimModify     = 1
	nimDelete     = 2
	nimSetVersion = 4
	trayID        = 1
)

var notifyIcon = syscall.NewLazyDLL("shell32.dll").NewProc("Shell_NotifyIconW")

type iconInfo struct {
	Icon, X, Y  uint32
	Mask, Color uintptr
}

func (i iconInfo) release() {
	if i.Mask != 0 {
		gdiCall("DeleteObject", i.Mask)
	}
	if i.Color != 0 {
		gdiCall("DeleteObject", i.Color)
	}
}

// Supply explicit monochrome and color bitmaps rather than asking CreateIcon
// to interpret raw XOR bits in the current display's device format.
func trayImage(controlled bool) (uintptr, indicatorExit) {
	var mask [32]byte
	var color [16 * 16]uint32
	rgb := uint32(0xff0d9488)
	if controlled {
		rgb = 0xfff43f5e
	}
	for n := range color {
		x, y := 2*(n%16)-15, 2*(n/16)-15
		if x*x+y*y < 215 {
			color[n] = rgb
		} else {
			mask[n/8] |= 128 >> (n % 8)
		}
	}
	source := iconInfo{Icon: 1,
		Mask:  gdiCall("CreateBitmap", 16, 16, 1, 1, uintptr(unsafe.Pointer(&mask))),
		Color: gdiCall("CreateBitmap", 16, 16, 1, 32, uintptr(unsafe.Pointer(&color))),
	}
	defer source.release()
	if source.Mask == 0 || source.Color == 0 {
		return 0, indicatorBitmap
	}
	icon := win("CreateIconIndirect", uintptr(unsafe.Pointer(&source)))
	if icon == 0 {
		return 0, indicatorIcon
	}
	var check iconInfo
	ok := win("GetIconInfo", icon, uintptr(unsafe.Pointer(&check)))
	defer check.release()
	if ok == 0 || check.Icon == 0 || check.Mask == 0 || check.Color == 0 {
		win("DestroyIcon", icon)
		return 0, indicatorIconInfo
	}
	return icon, 0
}

// Use an application-owned top-level class with the executable's icon.
// A message-only window would miss the Shell's TaskbarCreated broadcast.
const trayClassName = "Octact.Notification"

var trayModule = sync.OnceValue(func() uintptr {
	module, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
	if module == 0 || !registerTopLevel(module, wideText(trayClassName)) {
		return 0
	}
	return module
})

func trayReceiver() uintptr {
	module := trayModule()
	if module == 0 {
		return 0
	}
	return win("CreateWindowExW", 0, uintptr(unsafe.Pointer(wideText(trayClassName))),
		uintptr(unsafe.Pointer(wideText("Octact"))), 0x00cf0000, // WS_OVERLAPPEDWINDOW, hidden
		0, 0, 32, 32, 0, 0, module, 0)
}

func (t *trayIcon) notify(op uintptr) (bool, error) {
	ok, _, hint := notifyIcon.Call(op, uintptr(unsafe.Pointer(t)))
	// Only BOOL is authoritative. LastError is not guaranteed by the Shell.
	return int32(ok) != 0, hint
}

func (t *trayIcon) show(h uintptr, controlled bool) indicatorExit {
	if h == 0 || win("IsWindow", h) == 0 || t.HWND != 0 && t.HWND != h {
		return indicatorTrayWindow
	}
	icon, failure := trayImage(controlled)
	if failure != 0 {
		return failure
	}
	// NIF_MESSAGE | NIF_ICON | NIF_TIP | NIF_SHOWTIP
	data := trayIcon{Size: uint32(unsafe.Sizeof(*t)), HWND: h, ID: trayID, Flags: 0x87,
		Icon: icon, Callback: trayEvent, Version: 4}
	label := "Octact · 暂停远控"
	if controlled {
		label = "Octact · 受控中 · 点击暂停"
	}
	text, _ := syscall.UTF16FromString(label)
	copy(data.Tip[:], text)
	if t.HWND == 0 {
		// Add only the icon and callback using the original Shell contract.
		// Negotiate version 4 before setting its tooltip flags. Each stage
		// must succeed before the indicator may subscribe to the service.
		initial := trayIcon{Size: data.Size, HWND: h, ID: trayID,
			Flags: 3, Icon: icon, Callback: trayEvent}
		if ok, hint := initial.notify(nimAdd); !ok {
			win("DestroyIcon", icon)
			if win("FindWindowW", uintptr(unsafe.Pointer(wideText("Shell_TrayWnd"))), 0) == 0 {
				return indicatorNoTaskbar
			}
			switch hint {
			case syscall.ERROR_ACCESS_DENIED:
				return indicatorTrayDenied
			case syscall.Errno(1460): // ERROR_TIMEOUT
				return indicatorTrayTimeout
			}
			return indicatorTray
		}
		initial.Flags, initial.Version = 0, data.Version
		if ok, _ := initial.notify(nimSetVersion); !ok {
			data.remove()
			return indicatorVersion
		}
		if ok, _ := data.notify(nimModify); !ok {
			data.remove()
			return indicatorTrayConfigure
		}
	} else {
		if ok, _ := data.notify(nimModify); !ok {
			win("DestroyIcon", icon)
			return indicatorModify
		}
		win("DestroyIcon", t.Icon)
	}
	*t = data
	return 0
}

func (t *trayIcon) remove() {
	if t.HWND != 0 {
		t.notify(nimDelete)
		win("DestroyIcon", t.Icon)
		*t = trayIcon{}
	}
}

func stopEvent(msg nativeMessage) bool {
	if msg.kind == trayEvent {
		// NIM_ADD precedes NIM_SETVERSION. A click can already be queued
		// in the original format when the message loop starts.
		if msg.wp == trayID && msg.lp == 0x201 {
			return true
		}
		// NOTIFYICON_VERSION_4 packs the ID and event in lParam.
		event := uint16(msg.lp)
		return uint16(msg.lp>>16) == trayID && (event == 0x201 || event == 0x400 || event == 0x401)
	}
	return msg.kind == 0x201 || msg.kind == 0x10 || msg.kind == 0x12 || msg.kind == 0x100 && (msg.wp == 32 || msg.wp == 13)
}
func stopNow(ctx context.Context, stop *app.LocalLink) error {
	deadline, end := context.WithTimeout(ctx, time.Second)
	defer end()
	return stop.Pause(deadline)
}
