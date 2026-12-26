package main

import (
	"testing"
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
