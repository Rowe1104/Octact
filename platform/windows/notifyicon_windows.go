package main

import (
	"fmt"
	"sync/atomic"
	"syscall"
	"unsafe"
)

const (
	trayMessage = 0x8060 + iota
	trayUpdate
	trayShow
	trayQuit
)
const (
	nimAdd    = 0
	nimModify = 1
	nimDelete = 2
)

var notifyIcon = syscall.NewLazyDLL("shell32.dll").NewProc("Shell_NotifyIconW")

// NOTIFYICONDATAW, identical layout on Windows amd64 and arm64.
type iconData struct {
	size               uint32
	hwnd               uintptr
	id, flags, message uint32
	icon               uintptr
	tip                [128]uint16
	state, mask        uint32
	info               [256]uint16
	timeout            uint32
	title              [64]uint16
	infoFlags          uint32
	guid               syscall.GUID
	balloon            uintptr
}

type notificationArea struct {
	enabled, force     atomic.Bool
	counts             atomic.Uint64
	taskbarCreated     uintptr
	hidden, confirming bool // Only touched on the window thread.
}

func (platform) AllowForeground(pid int) {
	if pid > 0 && uint64(pid) < 0xffffffff {
		win("AllowSetForegroundWindow", uintptr(pid))
	}
}

func (s *webSurface) TraySupported() bool { return s.tray.enabled.Load() }

func (s *webSurface) SetInbound(peers, sessions int) {
	value := uint64(uint32(peers))<<32 | uint64(uint32(sessions))
	if s.tray.counts.Swap(value) != value {
		win("PostMessageW", s.hwnd, trayUpdate, 0, 0)
	}
}

func (s *webSurface) ForceQuit() {
	if !s.tray.force.Swap(true) && s.hwnd != 0 {
		win("PostMessageW", s.hwnd, trayQuit, 0, 0)
	}
}

func (n *notificationArea) status(light bool) (uintptr, string) {
	value := n.counts.Load()
	peers, sessions := uint32(value>>32), uint32(value)
	if peers == 0 && sessions == 0 {
		if light {
			return trayLightIconID, "当前无远程连接"
		}
		return trayDarkIconID, "当前无远程连接"
	}
	id := uintptr(trayDarkActiveIconID)
	if light {
		id = trayLightActiveIconID
	}
	if peers == 0 {
		return id, fmt.Sprintf("有 %d 个活动连接", sessions)
	}
	return id, fmt.Sprintf("已被 %d 台设备连接", peers)
}

func (s *webSurface) iconCommand(op uintptr) bool {
	data := iconData{hwnd: s.hwnd, id: 1}
	data.size = uint32(unsafe.Sizeof(data))
	if op != nimDelete {
		id, status := s.tray.status(lightPreference("SystemUsesLightTheme"))
		if id == trayDarkIconID || id == trayLightIconID {
			status = "服务运行中"
		}
		module, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
		data.icon = loadShellIcon(module, id, smCXSmIcon, uintptr(s.dpi()))
		if data.icon == 0 {
			return false
		}
		data.flags, data.message = 7, trayMessage // NIF_MESSAGE | NIF_ICON | NIF_TIP
		tip, _ := syscall.UTF16FromString("Octact · " + status)
		copy(data.tip[:], tip)
	}
	ok, _, _ := notifyIcon.Call(op, uintptr(unsafe.Pointer(&data)))
	return ok != 0
}

func (s *webSurface) refreshTray() {
	if s.tray.force.Load() {
		return
	}
	if s.TraySupported() && s.iconCommand(nimModify) {
		return
	}
	ok := s.iconCommand(nimAdd)
	s.tray.enabled.Store(ok)
	// Never strand a hidden window when Explorer or a resource is unavailable.
	if !ok && s.tray.hidden {
		s.showWindow()
	}
}

func (s *webSurface) removeTray() {
	if s.tray.enabled.Swap(false) {
		s.iconCommand(nimDelete)
	}
}

func (s *webSurface) showWindow() {
	if s.tray.force.Load() {
		return
	}
	if s.tray.hidden && s.frame.Maximized {
		win("ShowWindow", s.hwnd, 3)
	} else if win("IsIconic", s.hwnd) != 0 {
		win("ShowWindow", s.hwnd, 9)
	} else {
		win("ShowWindow", s.hwnd, 5)
	}
	s.tray.hidden = false
	win("SetForegroundWindow", s.hwnd)
}

func (s *webSurface) newTrayMenu() uintptr {
	menu := win("CreatePopupMenu")
	if menu == 0 {
		return 0
	}
	add := func(flags, id uintptr, label string) {
		win("AppendMenuW", menu, flags, id, uintptr(unsafe.Pointer(wideText(label))))
	}
	_, status := s.tray.status(false)
	add(1, 0, "Octact "+s.frame.Version+" · 服务运行中")
	add(1, 0, status)
	add(0x800, 0, "")
	add(0, 1, "打开 Octact")
	add(0x800, 0, "")
	add(0, 2, "退出 Octact")
	win("SetMenuDefaultItem", menu, 1, 0)
	return menu
}

func (s *webSurface) trayMenu() {
	menu := s.newTrayMenu()
	if menu == 0 {
		return
	}
	defer win("DestroyMenu", menu)
	var pos [2]int32
	if win("GetCursorPos", uintptr(unsafe.Pointer(&pos))) == 0 {
		return
	}
	win("SetForegroundWindow", s.hwnd)
	command := win("TrackPopupMenuEx", menu, 0x102, uintptr(pos[0]), uintptr(pos[1]), s.hwnd, 0)
	win("PostMessageW", s.hwnd, 0, 0, 0)
	switch command {
	case 1:
		s.showWindow()
	case 2:
		s.requestClose(true)
	}
}

func (s *webSurface) requestClose(exit bool) {
	if s.tray.force.Load() || s.tray.confirming {
		return
	}
	if !exit && s.TraySupported() && s.frame.CloseToTray != nil && s.frame.CloseToTray() {
		if !s.tray.hidden {
			s.savePlacement()
			s.tray.hidden = true
			win("ShowWindow", s.hwnd, 0)
		}
		return
	}
	if s.frame.Active != nil && s.frame.Active() > 0 {
		s.showWindow()
		s.tray.confirming = true
		answer := box(s.hwnd, "仍有活动入站连接。退出 Octact 会中断远程任务，确认关闭？", 0x124)
		s.tray.confirming = false
		if answer != 6 {
			return
		}
	}
	s.ForceQuit()
}

func (s *webSurface) trayEvent(m nativeMessage) bool {
	if s.tray.taskbarCreated != 0 && uintptr(m.kind) == s.tray.taskbarCreated {
		s.tray.enabled.Store(false)
		s.refreshTray()
		return true
	}
	switch m.kind {
	case 0x1a: // WM_SETTINGCHANGE, including ImmersiveColorSet
		s.refreshTray()
	case trayUpdate:
		s.refreshTray()
	case trayShow:
		s.showWindow()
	case trayMessage:
		switch m.lp {
		case 0x202, 0x203:
			s.showWindow() // WM_LBUTTONUP, WM_LBUTTONDBLCLK
		case 0x205:
			s.trayMenu()
		}
	case 0x10:
		s.requestClose(false)
	case trayQuit:
		s.removeTray()
		if !s.tray.hidden {
			s.savePlacement()
		}
		win("PostQuitMessage", 0)
	default:
		return false
	}
	return true
}
