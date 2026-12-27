package main

import (
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestTrayLayout(t *testing.T) {
	// shellapi.h NOTIFYICONDATAW and winuser.h ICONINFO, both 64-bit ABIs.
	var data trayIcon
	offsets := [...]uintptr{
		unsafe.Offsetof(data.HWND), unsafe.Offsetof(data.ID), unsafe.Offsetof(data.Flags),
		unsafe.Offsetof(data.Callback), unsafe.Offsetof(data.Icon), unsafe.Offsetof(data.Tip),
		unsafe.Offsetof(data.State), unsafe.Offsetof(data.Info), unsafe.Offsetof(data.Version),
		unsafe.Offsetof(data.Title), unsafe.Offsetof(data.InfoFlags), unsafe.Offsetof(data.GUID),
		unsafe.Offsetof(data.Balloon), unsafe.Sizeof(data),
	}
	if offsets != [...]uintptr{8, 16, 20, 24, 32, 40, 296, 304, 816, 820, 948, 952, 968, 976} {
		t.Fatalf("NOTIFYICONDATAW layout %v", offsets)
	}
	var info iconInfo
	if unsafe.Sizeof(info) != 32 || unsafe.Offsetof(info.Mask) != 16 || unsafe.Offsetof(info.Color) != 24 {
		t.Fatal("ICONINFO layout")
	}
}

func TestIndicatorStartupMessages(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h := trayReceiver()
	if h == 0 {
		t.Fatal("receiver")
	}
	defer win("DestroyWindow", h)
	const ready = trayEvent + 1
	urgent := make(chan struct{}, 1)
	var dispatched bool
	restore := subclass(h, func(m nativeMessage) bool {
		if m.kind == ready {
			dispatched = true
			return true
		}
		if stopEvent(m) {
			urgent <- struct{}{}
			return true
		}
		return false
	})
	if restore == nil {
		t.Fatal("subclass")
	}
	defer restore()
	if win("PostMessageW", h, ready, 0, 0) == 0 || pumpIndicator(urgent, 0) != 0 || !dispatched {
		t.Fatal("queued notification not dispatched before registration")
	}
	if win("PostMessageW", h, trayEvent, trayID, 0x201) == 0 || pumpIndicator(urgent, 0) != indicatorStop {
		t.Fatal("queued pre-version stop missed")
	}
	// Sent messages run inside PeekMessage even with an empty posted queue.
	sent := make(chan bool, 1)
	go func() {
		var result uintptr
		sent <- win("SendMessageTimeoutW", h, trayEvent, 0, trayID<<16|0x401,
			2, 2000, uintptr(unsafe.Pointer(&result))) != 0
	}()
	got := pumpIndicator(urgent, time.Second)
	if !<-sent || got != indicatorStop {
		t.Fatal("synchronous stop lost during retry")
	}
	if pumpIndicator(urgent, time.Millisecond) != 0 {
		t.Fatal("stale stop or failed queue wait")
	}
}

func TestTrayReceiver(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h := trayReceiver()
	if h == 0 {
		t.Fatal("tray callback window")
	}
	defer win("DestroyWindow", h)
	tid, _, _ := kernel.NewProc("GetCurrentThreadId").Call()
	if win("GetWindowThreadProcessId", h, 0) != tid || win("IsWindowVisible", h) != 0 || win("GetParent", h) != 0 {
		t.Fatal("expected a hidden top-level callback on the indicator thread")
	}
	var class [64]uint16
	if win("GetClassNameW", h, uintptr(unsafe.Pointer(&class)), uintptr(len(class))) == 0 ||
		syscall.UTF16ToString(class[:]) != trayClassName || win("GetWindowLongPtrW", h, ^uintptr(5)) != trayModule() {
		t.Fatal("callback class or GWLP_HINSTANCE mismatch")
	}
}

func TestTrayIconAndCallback(t *testing.T) {
	for _, controlled := range []bool{false, true} {
		icon, failure := trayImage(controlled)
		if failure != 0 || icon == 0 {
			t.Fatalf("controlled=%t stage=%s", controlled, failure)
		}
		if win("DestroyIcon", icon) == 0 {
			t.Fatal("icon ownership")
		}
	}
	var tray trayIcon
	if tray.show(0, false) != indicatorTrayWindow || tray != (trayIcon{}) {
		t.Fatal("invalid receiver accepted")
	}
	for _, tc := range []struct {
		packed uintptr
		want   bool
	}{
		{1<<16 | 0x201, true}, {1<<16 | 0x400, true}, {1<<16 | 0x401, true},
		{2<<16 | 0x201, false}, {1<<16 | 0x200, false}, {0x201, false},
	} {
		if stopEvent(nativeMessage{kind: trayEvent, wp: 0xabcdef01, lp: tc.packed}) != tc.want {
			t.Fatalf("incorrect version 4 dispatch for %x", tc.packed)
		}
	}
}
