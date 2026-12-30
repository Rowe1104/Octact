package main

import (
	"errors"
	"runtime"
	"strings"
	"sync"
	"syscall"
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
			id, label := s.tray.status(light, chinese)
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
	s.Window("locale:en-US")
	s.Window("locale:en-US")
	var event nativeMessage
	if win("PeekMessageW", uintptr(unsafe.Pointer(&event)), s.hwnd, trayUpdate, trayUpdate, 1) == 0 ||
		win("PeekMessageW", uintptr(unsafe.Pointer(&event)), s.hwnd, trayUpdate, trayUpdate, 1) != 0 {
		t.Fatal("expected a single tray refresh after locale change")
	}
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

func TestTrayLanguages(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for id, want := range map[uintptr]uiLanguage{0x0404: chinese, 0x0804: chinese, 0x0c04: chinese, 0x0411: english, 0: english} {
		if languageForID(id) != want {
			t.Fatal(id)
		}
	}
	s := &webSurface{frame: &ports.WindowState{Version: "v0.4.0"}}
	for _, tc := range []struct{ action, title, status, open, exit, failed string }{
		{"locale:zh-CN", "服务运行中", "当前无远程连接", "打开 Octact", "退出 Octact", "工作台启动失败"},
		{"locale:en-US", "Running", "No remote connections", "Open Octact", "Exit Octact", "Failed to start"},
	} {
		s.Window(tc.action)
		menu := s.newTrayMenu()
		if menu == 0 {
			t.Fatal("CreatePopupMenu")
		}
		defer win("DestroyMenu", menu)
		_, tip := s.tooltip(false)
		if tip != "Octact v0.4.0 · "+tc.title {
			t.Fatal(tip)
		}
		for i, want := range map[uintptr]string{0: tip, 1: tc.status, 3: tc.open, 5: tc.exit} {
			var buf [128]uint16
			win("GetMenuStringW", menu, i, uintptr(unsafe.Pointer(&buf[0])), 128, 0x400)
			if got := syscall.UTF16ToString(buf[:]); got != want {
				t.Fatal(i, got, want)
			}
		}
		body := s.tray.lang().startupFailure(errors.New("ERR_UNAVAILABLE · 路径 Ω"), "loader")
		for _, part := range []string{tc.failed, "路径 Ω", "OctactStage loader", "WebView2"} {
			if !strings.Contains(body, part) {
				t.Fatal(body)
			}
		}
	}
	for count, want := range map[uint64]string{1: "1 active connection", 2: "2 active connections", 1 << 32: "1 device connected", 2 << 32: "2 devices connected"} {
		s.tray.counts.Store(count)
		if _, tip := s.tooltip(true); !strings.HasSuffix(tip, want) {
			t.Fatal(tip)
		}
	}
}

func TestTrayTooltipUTF16Limit(t *testing.T) {
	var data iconData
	s := &webSurface{frame: &ports.WindowState{}}
	s.Window("locale:en-US")
	const prefix = "Octact "
	room := len(data.tip) - 1 - len(prefix)
	for _, tc := range []struct{ name, version, want string }{
		{"long version", strings.Repeat("版", 300), strings.Repeat("版", room)},
		{"pair fits", strings.Repeat("a", room-2) + "🚀more", strings.Repeat("a", room-2) + "🚀"},
		{"pair straddles limit", strings.Repeat("a", room-1) + "🚀more", strings.Repeat("a", room-1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.frame.Version = tc.version
			_, title := s.tooltip(false)
			if !data.setTooltip(title) {
				t.Fatal("long tooltip rejected")
			}
			if got := syscall.UTF16ToString(data.tip[:]); got != prefix+tc.want || data.tip[len(data.tip)-1] != 0 {
				t.Fatalf("invalid tooltip %q, last unit %#x", got, data.tip[len(data.tip)-1])
			}
		})
	}
	if data.setTooltip("invalid\x00title") {
		t.Fatal("embedded NUL accepted")
	}
}

func TestConcurrentTrayLocale(t *testing.T) {
	s := &webSurface{frame: &ports.WindowState{Version: "v0.4.0"}}
	var wg sync.WaitGroup
	for _, action := range []string{"locale:zh-CN", "locale:en-US"} {
		wg.Go(func() {
			for i := range 200 {
				s.Window(action)
				s.tray.counts.Store(uint64(i))
				_, tip := s.tooltip(false)
				if strings.Contains(tip, "Running") && strings.Contains(tip, "活动连接") ||
					strings.Contains(tip, "服务运行中") && strings.Contains(tip, "active connection") {
					t.Error(tip)
				}
			}
		})
	}
	wg.Wait()
}
