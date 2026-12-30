package main

import (
	"syscall"
	"unsafe"
)

// RT_GROUP_ICON IDs in packaging/release/icons.py. Dark/light is the taskbar.
const (
	appIconID             = 1
	trayDarkIconID        = 2
	trayDarkActiveIconID  = 3
	trayLightIconID       = 4
	trayLightActiveIconID = 5

	smCXIcon   = 11
	smCXSmIcon = 49
)

var metricsForDPI = user.NewProc("GetSystemMetricsForDpi")

func loadShellIcon(module, id, metric, dpi uintptr) uintptr {
	var size uintptr
	if metricsForDPI.Find() == nil {
		size, _, _ = metricsForDPI.Call(metric, dpi)
	}
	if size == 0 {
		size = win("GetSystemMetrics", metric)
	}
	// IMAGE_ICON, LR_SHARED. USER32 owns the handles across DPI changes.
	return win("LoadImageW", module, id, 1, size, size, 0x8000)
}

func setWindowIcons(hwnd, module, dpi uintptr) {
	for kind, metric := range [...]uintptr{smCXSmIcon, smCXIcon} {
		if icon := loadShellIcon(module, appIconID, metric, dpi); icon != 0 {
			win("SendMessageW", hwnd, 0x80, uintptr(kind), icon) // WM_SETICON
		}
	}
}

// Register a real top-level class so the default static-control renderer
// cannot paint a second copy of the title when a modal disables its owner.
func registerTopLevel(module uintptr, name *uint16) bool {
	var class struct {
		size, style                        uint32
		proc                               uintptr
		classExtra, windowExtra            int32
		instance, icon, cursor, background uintptr
		menu, name                         *uint16
		smallIcon                          uintptr
	}
	class.size = uint32(unsafe.Sizeof(class))
	class.style = 8 // CS_DBLCLKS
	class.proc = user.NewProc("DefWindowProcW").Addr()
	class.instance = module
	class.name = name
	class.cursor = win("LoadCursorW", 0, 32512)
	dpi := max(96, win("GetDpiForSystem"))
	class.icon = loadShellIcon(module, appIconID, smCXIcon, dpi)
	class.smallIcon = loadShellIcon(module, appIconID, smCXSmIcon, dpi)
	return win("RegisterClassExW", uintptr(unsafe.Pointer(&class))) != 0
}

func workbenchWindow(width, height uintptr) uintptr {
	module, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
	name := wideText("Octact.Workbench")
	if !registerTopLevel(module, name) {
		return 0
	}
	title := wideText("Octact")
	hwnd := win("CreateWindowExW", 0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(title)), 0x02cf0000, 0x80000000, 0, width, height, 0, 0, module, 0)
	if hwnd != 0 {
		setWindowIcons(hwnd, module, max(96, win("GetDpiForWindow", hwnd)))
	}
	return hwnd
}

// ICoreWebView2Settings9 makes the compositor translate CSS app-region
// into native caption hits, including double click, drag and system menu.
func enableCaption(settings *webCOM) bool {
	iid := syscall.GUID{Data1: 0x0528a73b, Data2: 0xe92d, Data3: 0x49f4, Data4: [8]byte{0x92, 0x7a, 0xe5, 0x47, 0xdd, 0xda, 0xa3, 0x7d}}
	var s *webCOM
	if settings.call(0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&s))) != 0 || s == nil {
		return false
	}
	defer s.call(2)
	return s.call(38, 1) == 0
}

func (s *webSurface) Window(action string) {
	switch action {
	case "locale:zh-CN", "locale:en-US":
		lang := english
		if action == "locale:zh-CN" {
			lang = chinese
		}
		if s.tray.language.Swap(uint32(lang)) != uint32(lang) && s.hwnd != 0 {
			win("PostMessageW", s.hwnd, trayUpdate, 0, 0)
		}
	case "show":
		win("PostMessageW", s.hwnd, trayShow, 0, 0)
	case "light", "dark":
		s.light = action == "light"
		s.frameTheme()
		win("InvalidateRect", s.hwnd, 0, 0)
	case "minimize", "maximize", "restore", "close":
		command := map[string]uintptr{"minimize": 0xf020, "maximize": 0xf030, "restore": 0xf120, "close": 0xf060}[action]
		win("PostMessageW", s.hwnd, 0x112, command, 0)
	}
}

// RtlGetVersion returns the OS build even without a compatibility manifest.
func windowsBuild() uint32 {
	var info struct {
		size, major, minor, build, platform uint32
		servicePack                         [128]uint16
	}
	info.size = uint32(unsafe.Sizeof(info))
	status, _, _ := syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion").Call(uintptr(unsafe.Pointer(&info)))
	if status != 0 {
		return 0
	}
	return info.build
}

var dwm = syscall.NewLazyDLL("dwmapi.dll")

func (s *webSurface) attribute(id uintptr, value uint32) bool {
	hr, _, _ := dwm.NewProc("DwmSetWindowAttribute").Call(s.hwnd, id, uintptr(unsafe.Pointer(&value)), 4)
	return int32(hr) >= 0
}

func (s *webSurface) frameTheme() {
	dark, border := uint32(1), uint32(0x0043403f)
	if s.light {
		dark, border = 0, 0x00e1dedd
	}
	s.attribute(20, dark)   // DWMWA_USE_IMMERSIVE_DARK_MODE
	s.attribute(34, border) // DWMWA_BORDER_COLOR
}

type windowCorners struct {
	legacy, updating, notified bool
	preference                 uint32
	width, height, radius      int32
}

// Only change DWM policy on transitions. A failed preference sticks to the
// region path so a later successful call cannot leave a stale HRGN behind.
func (c *windowCorners) native(maximized bool, set func(uintptr, uint32) bool) bool {
	if c.legacy {
		return false
	}
	want := uint32(2) // DWMWCP_ROUND
	if maximized {
		want = 1 // DWMWCP_DONOTROUND
	}
	if c.preference != want {
		c.legacy = !set(33, want)
		c.preference = want
	}
	return !c.legacy
}

func cornerRadius(dpi int32) int32 {
	return (8*dpi + 48) / 96 // MulDiv(8, dpi, 96)
}

func (s *webSurface) syncCorners() {
	c := &s.corners
	// SetWindowRgn can synchronously dispatch window position messages.
	if c.updating || win("IsIconic", s.hwnd) != 0 {
		return
	}
	c.updating = true
	defer func() { c.updating = false }()
	maximized := win("IsZoomed", s.hwnd) != 0
	if !c.native(maximized, s.attribute) {
		s.clipWindow(maximized)
	}
	if s.received {
		s.captionState()
	}
}

func (s *webSurface) clipWindow(maximized bool) {
	c := &s.corners
	if maximized {
		if c.radius != 0 && win("SetWindowRgn", s.hwnd, 0, 1) != 0 {
			c.radius = 0
		}
		return
	}
	var rect winRect
	if win("GetWindowRect", s.hwnd, uintptr(unsafe.Pointer(&rect))) == 0 {
		return
	}
	w, h, r := rect.r-rect.l, rect.b-rect.t, cornerRadius(s.dpi())
	if w <= 0 || h <= 0 || (w == c.width && h == c.height && r == c.radius) {
		return
	}
	diameter := uintptr(2 * r)
	region := gdiCall("CreateRoundRectRgn", 0, 0, uintptr(w+1), uintptr(h+1), diameter, diameter)
	if region == 0 {
		return
	}
	if win("SetWindowRgn", s.hwnd, region, 1) == 0 {
		// USER32 takes ownership only on success.
		gdiCall("DeleteObject", region)
		return
	}
	c.width, c.height, c.radius = w, h, r
}

func (s *webSurface) captionState() {
	state := "window:normal"
	if win("IsZoomed", s.hwnd) != 0 {
		state = "window:maximized"
	}
	if s.corners.legacy && !s.corners.notified {
		s.corners.notified = true
		s.Deliver("window:rounded:css")
	}
	if s.lastState != state {
		s.lastState = state
		s.Deliver(state)
	}
}

func (s *webSurface) dpi() int32 {
	return max(96, int32(win("GetDpiForWindow", s.hwnd)))
}
func (s *webSurface) edge() int32 {
	if win("IsZoomed", s.hwnd) != 0 {
		return 0
	}
	return (5*s.dpi() + 48) / 96
}

func edgeHit(r winRect, x, y, e int32) uintptr {
	if e == 0 {
		return 1
	}
	left, right, top, bottom := x < r.l+e, x >= r.r-e, y < r.t+e, y >= r.b-e
	switch {
	case top && left:
		return 13
	case top && right:
		return 14
	case bottom && left:
		return 16
	case bottom && right:
		return 17
	case left:
		return 10
	case right:
		return 11
	case top:
		return 12
	case bottom:
		return 15
	}
	return 1
}

func (s *webSurface) backgroundColor() uintptr {
	if s.light {
		return 0xffffff
	}
	return 0x232120
}

func (s *webSurface) background(dc uintptr) {
	var r winRect
	win("GetClientRect", s.hwnd, uintptr(unsafe.Pointer(&r)))
	gdi := syscall.NewLazyDLL("gdi32.dll")
	brush, _, _ := gdi.NewProc("CreateSolidBrush").Call(s.backgroundColor())
	if brush != 0 {
		win("FillRect", dc, uintptr(unsafe.Pointer(&r)), brush)
		gdi.NewProc("DeleteObject").Call(brush)
	}
}

// Preserve WS_THICKFRAME, WS_SYSMENU and WS_CAPTION for native sizing,
// Alt+Space, keyboard snapping and shell animations. The client occupies
// the whole frame. Only the DPI-scaled edge remains outside the WebView.
func (s *webSurface) installFrame(handle func(nativeMessage) bool) func() {
	const wndProc = ^uintptr(3)
	previous := win("GetWindowLongPtrW", s.hwnd, wndProc)
	if previous == 0 {
		return nil
	}
	move := kernel.NewProc("RtlMoveMemory")
	proc := syscall.NewCallback(func(h, kind, wp, lp uintptr) uintptr {
		switch kind {
		case 0x11: // WM_QUERYENDSESSION
			s.ForceQuit()
			return 1
		case 0x16: // WM_ENDSESSION
			if wp != 0 {
				s.ForceQuit()
			}
			return 0
		case 0x83: // WM_NCCALCSIZE
			if wp != 0 && win("IsZoomed", h) != 0 {
				var info struct {
					size          uint32
					monitor, work winRect
					flags         uint32
				}
				info.size = uint32(unsafe.Sizeof(info))
				monitor := win("MonitorFromRect", lp, 2)
				if win("GetMonitorInfoW", monitor, uintptr(unsafe.Pointer(&info))) != 0 {
					move.Call(lp, uintptr(unsafe.Pointer(&info.work)), unsafe.Sizeof(info.work))
				}
			}
			return 0
		case 0x84: // WM_NCHITTEST
			var rect winRect
			win("GetWindowRect", h, uintptr(unsafe.Pointer(&rect)))
			return edgeHit(rect, int32(int16(lp)), int32(int16(lp>>16)), s.edge())
		case 0xa1: // WM_NCLBUTTONDOWN: start a native sizing loop at the hit edge.
			if wp >= 10 && wp <= 17 && s.edge() != 0 {
				win("ReleaseCapture")
				return win("SendMessageW", h, 0x112, 0xf001+wp-10, lp)
			}
		case 0x24: // WM_GETMINMAXINFO
			win("CallWindowProcW", previous, h, kind, wp, lp)
			dpi := s.dpi()
			minTrack := [2]int32{720 * dpi / 96, 480 * dpi / 96}
			move.Call(lp+24, uintptr(unsafe.Pointer(&minTrack)), unsafe.Sizeof(minTrack))
			return 0
		case 0x2e0: // WM_DPICHANGED
			module, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
			setWindowIcons(h, module, wp&0xffff)
			s.refreshTray()
			var r winRect
			move.Call(uintptr(unsafe.Pointer(&r)), lp, unsafe.Sizeof(r))
			win("SetWindowPos", h, 0, uintptr(r.l), uintptr(r.t), uintptr(r.r-r.l), uintptr(r.b-r.t), 0x14)
			s.syncCorners()
			s.resize()
			return 0
		case 0x14:
			return 1
		case 0x318: // WM_PRINTCLIENT
			s.background(wp)
			return 0
		case 0xf: // WM_PAINT
			var paint [16]uintptr
			dc := win("BeginPaint", h, uintptr(unsafe.Pointer(&paint[0])))
			if dc != 0 {
				s.background(dc)
				win("EndPaint", h, uintptr(unsafe.Pointer(&paint[0])))
			}
			return 0
		}
		if handle(nativeMessage{hwnd: h, kind: uint32(kind), wp: wp, lp: lp}) {
			return 0
		}
		return win("CallWindowProcW", previous, h, kind, wp, lp)
	})
	if win("SetWindowLongPtrW", s.hwnd, wndProc, proc) == 0 {
		return nil
	}
	s.corners.legacy = windowsBuild() < 22000
	s.syncCorners()
	s.frameTheme()
	if !s.corners.legacy {
		margins := [4]int32{0, 0, 1, 0}
		dwm.NewProc("DwmExtendFrameIntoClientArea").Call(s.hwnd, uintptr(unsafe.Pointer(&margins)))
	}
	return func() { win("SetWindowLongPtrW", s.hwnd, wndProc, previous) }
}
