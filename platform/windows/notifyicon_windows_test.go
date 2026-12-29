package main

import (
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"octact/core/ports"
)

func TestNotificationArea(t *testing.T) {
	if size := unsafe.Sizeof(iconData{}); size != 976 {
		t.Fatalf("unexpected NOTIFYICONDATAW size %d", size)
	}
	s := &webSurface{frame: &ports.WindowState{CloseToTray: func() bool { return true }}}
	for _, tc := range []struct {
		peers, sessions int
		dark, light     uintptr
		label           string
	}{
		{0, 0, 2, 4, "当前无远程连接"}, {2, 3, 3, 5, "已被 2 台设备连接"}, {0, 1, 3, 5, "活动连接"},
	} {
		s.tray.counts.Store(uint64(tc.peers)<<32 | uint64(tc.sessions))
		for light, want := range map[bool]uintptr{false: tc.dark, true: tc.light} {
			id, label := s.tray.status(light)
			if id != want || !strings.Contains(label, tc.label) {
				t.Fatal(id, label)
			}
		}
	}
	s.requestClose(false)
	if !s.tray.force.Load() {
		t.Fatal("missing notification area must exit")
	}
	s.tray.enabled.Store(true)
	s.ForceQuit()
	if !s.tray.force.Load() {
		t.Fatal("forced exit lost")
	}
}

func TestTrayMenuAndClose(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	state := &ports.WindowState{Version: "v0.3.0", CloseToTray: func() bool { return true }}
	s := &webSurface{frame: state}
	menu := s.newTrayMenu()
	if menu == 0 {
		t.Fatal("CreatePopupMenu")
	}
	defer win("DestroyMenu", menu)
	if win("GetMenuItemCount", menu) != 6 || win("GetMenuDefaultItem", menu, 0, 0) != 1 ||
		win("GetMenuItemID", menu, 5) != 2 {
		t.Fatal("unexpected tray actions")
	}
	for i := uintptr(0); i < 2; i++ {
		if win("GetMenuState", menu, i, 0x400)&1 == 0 {
			t.Fatal("status not disabled")
		}
	}
	s.hwnd = win("CreateWindowExW", 0, uintptr(unsafe.Pointer(wideText("STATIC"))), 0, 0x80000000, 0, 0, 800, 560, 0, 0, 0, 0)
	if s.hwnd == 0 {
		t.Fatal("test window")
	}
	defer win("DestroyWindow", s.hwnd)
	s.tray.enabled.Store(true)
	s.requestClose(false)
	if !s.tray.hidden || s.tray.force.Load() {
		t.Fatal("should hide")
	}
	s.ForceQuit()
	s.ForceQuit()
	var m nativeMessage
	if !s.tray.force.Load() || win("PeekMessageW", uintptr(unsafe.Pointer(&m)), s.hwnd, trayQuit, trayQuit, 1) == 0 ||
		win("PeekMessageW", uintptr(unsafe.Pointer(&m)), s.hwnd, trayQuit, trayQuit, 1) != 0 {
		t.Fatal("expected exactly one forced exit")
	}
}
