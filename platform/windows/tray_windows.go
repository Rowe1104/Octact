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

type trayIcon struct {
	Size                uint32
	HWND                uintptr
	ID, Flags, Callback uint32
	Icon                uintptr
	Tip                 [128]uint16
	State, Mask         uint32
	Info                [256]uint16
	Timeout             uint32
	Title               [64]uint16
	InfoFlags           uint32
	GUID                [16]byte
	Balloon             uintptr
}

var notifyIcon = syscall.NewLazyDLL("shell32.dll").NewProc("Shell_NotifyIconW")

func (t *trayIcon) show(h uintptr, controlled bool) bool {
	var alpha [32]byte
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
			alpha[n/8] |= 128 >> (n % 8)
		}
	}
	icon := win("CreateIcon", 0, 16, 16, 1, 32, uintptr(unsafe.Pointer(&alpha)), uintptr(unsafe.Pointer(&color)))
	if icon == 0 {
		return false
	}
	defer win("DestroyIcon", icon)
	op := uintptr(0)
	if t.HWND != 0 {
		op = 1
	}
	t.Size = uint32(unsafe.Sizeof(*t))
	t.HWND = h
	t.ID = 1
	t.Flags = 7
	t.Icon = icon
	t.Callback = trayEvent
	label := "Octact · 暂停远控"
	if controlled {
		label = "Octact · 受控中 · 点击暂停"
	}
	text, _ := syscall.UTF16FromString(label)
	copy(t.Tip[:], text)
	ok, _, _ := notifyIcon.Call(op, uintptr(unsafe.Pointer(t)))
	return ok != 0
}
func (t *trayIcon) remove() { notifyIcon.Call(2, uintptr(unsafe.Pointer(t))) }
func stopEvent(msg nativeMessage) bool {
	return msg.kind == trayEvent && msg.wp == 1 && msg.lp == 0x201 || msg.kind == 0x201 || msg.kind == 0x10 || msg.kind == 0x12 || msg.kind == 0x100 && (msg.wp == 32 || msg.wp == 13)
}
func stopNow(ctx context.Context, stop *app.LocalLink) error {
	deadline, end := context.WithTimeout(ctx, time.Second)
	defer end()
	return stop.Pause(deadline)
}
