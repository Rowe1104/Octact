package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"image"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"octact/core/ports"
)

const (
	noWindow     ports.GUIError = "ERR_WINDOW_NOT_FOUND"
	noSession    ports.GUIError = "ERR_SESSION_UNAVAILABLE"
	locked       ports.GUIError = "ERR_DESKTOP_LOCKED"
	deniedGUI    ports.GUIError = "ERR_OS_PERMISSION_REQUIRED"
	invalidFrame ports.GUIError = "ERR_CAPTURE_INVALID"
	staleGUI     ports.GUIError = "ERR_ELEMENT_STALE"
	failedInput  ports.GUIError = "ERR_INPUT_FAILED"
)

var (
	wts        = syscall.NewLazyDLL("wtsapi32.dll")
	graphics   = syscall.NewLazyDLL("gdi32.dll")
	monitorDPI = syscall.NewLazyDLL("shcore.dll").NewProc("GetDpiForMonitor")
)

//go:uintptrescapes
func win(name string, args ...uintptr) uintptr { r, _, _ := user.NewProc(name).Call(args...); return r }

//go:uintptrescapes
func gdiCall(name string, args ...uintptr) uintptr {
	r, _, _ := graphics.NewProc(name).Call(args...)
	return r
}
func perMonitor() bool {
	if win("SetProcessDpiAwarenessContext", ^uintptr(3)) != 0 {
		return true
	}
	return win("AreDpiAwarenessContextsEqual", win("GetThreadDpiAwarenessContext"), ^uintptr(3)) != 0
}

type nativeGUI struct {
	instance     string
	acting       atomic.Bool
	pending      atomic.Pointer[foregroundCheck]
	epoch        atomic.Uint64
	active       atomic.Bool
	disconnected atomic.Bool
}

func newNativeGUI(ctx context.Context, instance string) *nativeGUI {
	g := &nativeGUI{instance: instance + "-" + rand.Text()}
	ready := make(chan struct{})
	go g.watch(ctx, ready)
	<-ready
	return g
}

// Keep an event generation even when no RPC is polling the desktop.
func (g *nativeGUI) watch(ctx context.Context, ready chan struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	class, _ := syscall.UTF16PtrFromString("STATIC")
	h := win("CreateWindowExW", 0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	if h == 0 {
		close(ready)
		return
	}
	defer win("DestroyWindow", h)
	restore := subclass(h, func(msg nativeMessage) bool {
		if msg.kind == 0x2b1 || msg.kind == 0x7e {
			g.epoch.Add(1)
			g.pending.Store(nil)
			if msg.kind == 0x2b1 && (msg.wp == 2 || msg.wp == 4 || msg.wp == 6) {
				g.disconnected.Store(true)
			}
		}
		return false
	})
	if restore == nil {
		close(ready)
		return
	}
	defer restore()
	ok, _, _ := wts.NewProc("WTSRegisterSessionNotification").Call(h, 0)
	if ok == 0 {
		close(ready)
		return
	}
	defer wts.NewProc("WTSUnRegisterSessionNotification").Call(h)
	g.epoch.Store(1)
	g.active.Store(true)
	defer g.active.Store(false)
	defer g.pending.Store(nil)
	close(ready)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			var msg nativeMessage
			for win("PeekMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1) != 0 {

				win("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
			}
			// Invalidate an outstanding check on observed loss of continuity
			// between requests. This path never sends a window message.
			if check := g.pending.Load(); check != nil && (!time.Now().Before(check.expires) || !check.stillCurrent()) {
				g.pending.CompareAndSwap(check, nil)
			}
		}
	}
}

type nativeMessage struct {
	hwnd    uintptr
	kind    uint32
	wp, lp  uintptr
	ms      uint32
	x, y    int32
	private uint32
}

func defaultDesktop() bool {
	d := win("OpenInputDesktop", 0, 0, 0x101)
	if d == 0 {
		return false
	}
	defer win("CloseDesktop", d)
	tid, _, _ := kernel.NewProc("GetCurrentThreadId").Call()
	return desktopNamedDefault(d) && desktopNamedDefault(win("GetThreadDesktop", tid))
}
func desktopNamedDefault(d uintptr) bool {
	var b [128]uint16
	var n uint32
	return win("GetUserObjectInformationW", d, 2, uintptr(unsafe.Pointer(&b)), unsafe.Sizeof(b), uintptr(unsafe.Pointer(&n))) != 0 && syscall.UTF16ToString(b[:]) == "Default"
}
func activeSession() (uint32, ports.GUIError) {
	type session struct {
		id    uint32
		name  *uint16
		state uint32
	}
	var sessions *session
	var count, id uint32
	if ok, _, _ := kernel.NewProc("ProcessIdToSessionId").Call(uintptr(os.Getpid()), uintptr(unsafe.Pointer(&id))); ok == 0 || id == 0 {
		return 0, noSession
	}
	ok, _, _ := wts.NewProc("WTSEnumerateSessionsW").Call(0, 0, 1, uintptr(unsafe.Pointer(&sessions)), uintptr(unsafe.Pointer(&count)))
	if ok == 0 {
		return 0, noSession
	}
	defer wts.NewProc("WTSFreeMemory").Call(uintptr(unsafe.Pointer(sessions)))
	found := false
	for _, s := range unsafe.Slice(sessions, count) {
		if s.state == 0 {
			if s.id != id {
				return 0, noSession
			}
			found = true
		}
	}
	if !found {
		return 0, noSession
	}
	if !defaultDesktop() {
		return 0, locked
	}
	return id, ""
}

type winRect struct{ l, t, r, b int32 }

func (r winRect) rect(scale float64) ports.Rect {
	return ports.Rect{X: int(float64(r.l) / scale), Y: int(float64(r.t) / scale), Width: max(1, int(float64(r.r-r.l)/scale+.5)), Height: max(1, int(float64(r.b-r.t)/scale+.5))}
}

type enumeration struct{ handles []uintptr }

var callbacks sync.Map
var callbackID atomic.Uint64

func registerList() (uintptr, *enumeration) {
	key := uintptr(callbackID.Add(1))
	list := new(enumeration)
	callbacks.Store(key, list)
	return key, list
}
func collect(h, key uintptr) uintptr {
	v, ok := callbacks.Load(key)
	if !ok {
		return 0
	}
	list := v.(*enumeration)
	if len(list.handles) >= 8193 {
		return 0
	}
	list.handles = append(list.handles, h)
	return 1
}

var windowCallback = syscall.NewCallback(collect)
var monitorCallback = syscall.NewCallback(func(h, _, _, key uintptr) uintptr { return collect(h, key) })

func monitors() ([]ports.Display, ports.GUIError) {
	key, list := registerList()
	defer callbacks.Delete(key)
	if win("EnumDisplayMonitors", 0, 0, monitorCallback, key) == 0 || len(list.handles) == 0 {
		return nil, "ERR_HEADLESS_DISPLAY"
	}
	if len(list.handles) > 16 {
		return nil, "ERR_LIMIT"
	}
	var displays []ports.Display
	for i, h := range list.handles {
		var info struct {
			Size          uint32
			Monitor, Work winRect
			Flags         uint32
		}
		info.Size = uint32(unsafe.Sizeof(info))
		var x, y uint32
		hr, _, _ := monitorDPI.Call(h, 0, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y)))
		if hr != 0 || x == 0 || win("GetMonitorInfoW", h, uintptr(unsafe.Pointer(&info))) == 0 {
			return nil, deniedGUI
		}
		scale := float64(x) / 96
		displays = append(displays, ports.Display{ID: fmt.Sprintf("d%d", i), Logical: info.Monitor.rect(scale), Physical: info.Monitor.rect(1), Scale: scale})
	}
	return displays, ""
}
func (g *nativeGUI) Session(context.Context) (ports.SessionInfo, ports.GUIError) {
	var s ports.SessionInfo
	if !g.active.Load() || g.disconnected.Load() {
		return s, noSession
	}
	id, e := activeSession()
	if e != "" {
		return s, e
	}
	if win("AreDpiAwarenessContextsEqual", win("GetThreadDpiAwarenessContext"), ^uintptr(3)) == 0 {
		return s, "ERR_UNAVAILABLE"
	}
	s.Generation = fmt.Sprintf("%s-%d-%d", g.instance, id, g.epoch.Load())
	s.Primary = "Ctrl"
	s.Displays, e = monitors()
	return s, e
}
func (g *nativeGUI) check(ctx context.Context, generation string) ports.GUIError {
	if ctx.Err() != nil {
		return "ERR_CANCELLED"
	}
	s, e := g.Session(ctx)
	if e != "" {
		return e
	}
	if s.Generation != generation {
		return noSession
	}
	return ""
}
func integrity(pid uint32) (uint32, ports.GUIError) {
	h, e := syscall.OpenProcess(0x1000, false, pid)
	if e != nil {
		return 0, deniedGUI
	}
	defer syscall.CloseHandle(h)
	var t syscall.Token
	if syscall.OpenProcessToken(h, syscall.TOKEN_QUERY, &t) != nil {
		return 0, deniedGUI
	}
	defer t.Close()
	var b struct {
		Label syscall.SIDAndAttributes
		Data  [128]byte
	}
	var n uint32
	if syscall.GetTokenInformation(t, 25, (*byte)(unsafe.Pointer(&b)), uint32(unsafe.Sizeof(b)), &n) != nil {
		return 0, deniedGUI
	}
	sid, e := b.Label.Sid.String()
	if e != nil || !strings.HasPrefix(sid, "S-1-16-") {
		return 0, deniedGUI
	}
	value, e := strconv.ParseUint(strings.TrimPrefix(sid, "S-1-16-"), 10, 32)
	if e != nil {
		return 0, deniedGUI
	}
	return uint32(value), ""
}
func windowPID(h uintptr) uint32 {
	var pid uint32
	win("GetWindowThreadProcessId", h, uintptr(unsafe.Pointer(&pid)))
	return pid
}
func nameOf(h uintptr) (string, ports.GUIError) {
	var b [4097]uint16
	n, _, err := user.NewProc("GetWindowTextW").Call(h, uintptr(unsafe.Pointer(&b)), uintptr(len(b)))
	if n == 0 && err != syscall.Errno(0) {
		if win("IsWindow", h) == 0 {
			return "", noWindow
		}
		return "", deniedGUI
	}
	if n >= uintptr(len(b)-1) {
		return "", "ERR_LIMIT"
	}
	s := syscall.UTF16ToString(b[:n])
	if strings.ContainsRune(s, '\uFFFD') {
		return "", "ERR_ENCODING"
	}
	return s, ""
}
func windowRect(h uintptr) (winRect, bool) {
	var r winRect
	ok := win("GetWindowRect", h, uintptr(unsafe.Pointer(&r))) != 0 && r.r > r.l && r.b > r.t
	return r, ok
}
func windowOf(h uintptr, session string) (ports.Window, ports.GUIError) {
	var w ports.Window
	pid := windowPID(h)
	r, ok := windowRect(h)
	dpi := win("GetDpiForWindow", h)
	if !ok || pid == 0 || dpi == 0 || win("IsWindowVisible", h) == 0 {
		return w, noWindow
	}
	name, e := nameOf(h)
	if e != "" {
		return w, e
	}
	level, err := integrity(pid)
	// An unreadable token must never imply that input is safe.
	scale := float64(dpi) / 96
	client, valid := clientRect(h)
	var physical ports.Rect
	if valid {
		physical = client.rect(1)
	}
	return ports.Window{Foreground: win("GetForegroundWindow") == h, Client: physical, Session: session, ID: strconv.FormatUint(uint64(h), 10), PID: int(pid), Title: name, Elevated: err != "" || level >= 0x3000, Minimized: win("IsIconic", h) != 0, Physical: r.rect(1), Logical: r.rect(scale), Scale: scale}, ""
}
func (g *nativeGUI) PinnedWindow(ctx context.Context, generation, id string, pid int) (ports.Window, ports.GUIError) {
	if code := g.check(ctx, generation); code != "" {
		return ports.Window{}, code
	}
	h := handleID(id)
	if h == 0 || strconv.FormatUint(uint64(h), 10) != id || windowPID(h) != uint32(pid) {
		return ports.Window{}, noWindow
	}
	// Keep the exact same EnumWindows boundary as gui_windows.
	key, list := registerList()
	defer callbacks.Delete(key)
	if win("EnumWindows", windowCallback, key) == 0 {
		return ports.Window{}, unavailableGUI
	}
	for _, hwnd := range list.handles {
		if hwnd != h {
			continue
		}
		w, code := windowOf(h, generation)
		if code != "" {
			return ports.Window{}, code
		}
		if w.PID != pid {
			return ports.Window{}, noWindow
		}
		return w, g.check(ctx, generation)
	}
	return ports.Window{}, noWindow
}

func (g *nativeGUI) Windows(ctx context.Context, generation string) ([]ports.Window, ports.GUIError) {
	if e := g.check(ctx, generation); e != "" {
		return nil, e
	}
	key, list := registerList()
	defer callbacks.Delete(key)
	if win("EnumWindows", windowCallback, key) == 0 {
		return nil, "ERR_UNAVAILABLE"
	}
	var result []ports.Window
	for _, h := range list.handles {
		if ctx.Err() != nil {
			return nil, "ERR_CANCELLED"
		}
		if win("IsWindowVisible", h) == 0 {
			continue
		}
		w, e := windowOf(h, generation)
		if e == noWindow {
			continue
		}
		if e != "" {
			return nil, e
		}
		result = append(result, w)
	}
	return result, g.check(ctx, generation)
}
func handleID(id string) uintptr { h, _ := strconv.ParseUint(id, 10, 64); return uintptr(h) }
func targetWindow(w ports.Window) (uintptr, ports.GUIError) {
	return checkTargetWindow(w, false)
}

func checkTargetWindow(w ports.Window, dragging bool) (uintptr, ports.GUIError) {
	h := handleID(w.ID)
	current, e := windowOf(h, w.Session)
	if e != "" || !matchesTarget(w, current, dragging) {
		return 0, noWindow
	}
	return h, ""
}
func sameInputTarget(w, current ports.Window) bool {
	return matchesTarget(w, current, false)
}

// A stroke may add a dirty marker to the title. Only after the button
// press has been confirmed may that presentation change be ignored.
func matchesTarget(w, current ports.Window, dragging bool) bool {
	return current.Session == w.Session && current.ID == w.ID && current.PID == w.PID && current.Physical == w.Physical &&
		current.Scale == w.Scale && current.Client == w.Client && current.Minimized == w.Minimized &&
		(dragging || current.Title == w.Title)
}

func clientRect(h uintptr) (winRect, bool) {
	var r winRect
	var pt [2]int32
	if win("GetClientRect", h, uintptr(unsafe.Pointer(&r))) == 0 || r.r <= 0 || r.b <= 0 || win("ClientToScreen", h, uintptr(unsafe.Pointer(&pt))) == 0 {
		return r, false
	}
	return winRect{pt[0], pt[1], pt[0] + r.r, pt[1] + r.b}, true
}
func normalized(r, c winRect) ports.Bounds {
	point := func(x, y int32) ports.Point {
		return ports.Point{X: min(1, max(0, float64(x-c.l)/float64(c.r-c.l))), Y: min(1, max(0, float64(y-c.t)/float64(c.b-c.t)))}
	}
	return ports.Bounds{Start: point(r.l, r.t), End: point(r.r, r.b)}
}
func (g *nativeGUI) Controls(ctx context.Context, w ports.Window) ([]ports.Element, ports.GUIError) {
	return g.controls(ctx, w, false)
}

var _ ports.InputControlReader = (*nativeGUI)(nil)

func (g *nativeGUI) InputControls(ctx context.Context, w ports.Window) ([]ports.Element, ports.GUIError) {
	return g.controls(ctx, w, true)
}

func (g *nativeGUI) controls(ctx context.Context, w ports.Window, forInput bool) ([]ports.Element, ports.GUIError) {
	if e := g.check(ctx, w.Session); e != "" {
		return nil, e
	}
	elements, code := automationTree(ctx, w, forInput, nil, nil)
	if code != "" {
		return nil, code
	}
	return elements, g.check(ctx, w.Session)
}
func (g *nativeGUI) Capture(ctx context.Context, w ports.Window) (image.Image, ports.GUIError) {
	if e := g.check(ctx, w.Session); e != "" {
		return nil, e
	}
	im, e := printWindow(w)
	if e != "" {
		return nil, e
	}
	if _, code := targetWindow(w); code != "" {
		return nil, code
	}
	return im, g.check(ctx, w.Session)
}
func printWindow(w ports.Window) (image.Image, ports.GUIError) {
	h, e := targetWindow(w)
	if e != "" {
		return nil, e
	}
	if w.Minimized {
		return nil, invalidFrame
	}
	if win("IsHungAppWindow", h) != 0 {
		return nil, invalidFrame
	}
	return capturePixels(h, w.Physical)
}

func (g *nativeGUI) CaptureDisplay(ctx context.Context, s ports.SessionInfo, d ports.Display) (image.Image, ports.GUIError) {
	if e := g.check(ctx, s.Generation); e != "" {
		return nil, e
	}
	im, e := capturePixels(0, d.Physical)
	if e != "" {
		return nil, e
	}
	return im, g.check(ctx, s.Generation)
}

func capturePixels(h uintptr, r ports.Rect) (image.Image, ports.GUIError) {
	width, height := r.Width, r.Height
	if width <= 0 || height <= 0 || width > (24<<20)/height {
		return nil, "ERR_LIMIT"
	}
	// GdiFlush drains the calling thread's batch. Keep the DC on that
	// thread until all deferred GDI cleanup, including ReleaseDC, finishes.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dc := win("GetWindowDC", h)
	if dc == 0 {
		return nil, deniedGUI
	}
	defer win("ReleaseDC", h, dc)
	mem := gdiCall("CreateCompatibleDC", dc)
	if mem == 0 {
		return nil, invalidFrame
	}
	defer gdiCall("DeleteDC", mem)
	var pixels *byte
	info := [10]uint32{40, uint32(width), uint32(-height), 1 | 32<<16}
	bmp := gdiCall("CreateDIBSection", dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&pixels)), 0, 0)
	if bmp == 0 || pixels == nil {
		return nil, invalidFrame
	}
	defer gdiCall("DeleteObject", bmp)
	old := gdiCall("SelectObject", mem, bmp)
	if old == 0 {
		return nil, invalidFrame
	}
	defer gdiCall("SelectObject", mem, old)
	raw := unsafe.Slice(pixels, width*height*4)
	clear(raw)
	var captured bool
	if h == 0 {
		// SRCCOPY | CAPTUREBLT from the virtual screen, including negative origins.
		captured = gdiCall("BitBlt", mem, 0, 0, uintptr(width), uintptr(height), dc, uintptr(r.X), uintptr(r.Y), 0x40cc0020) != 0
	} else {
		captured = win("PrintWindow", h, mem, 2) != 0
	}
	return capturedFrame(raw, width, height, captured && gdiCall("GdiFlush") != 0)
}

func capturedFrame(raw []byte, width, height int, captured bool) (image.Image, ports.GUIError) {
	if !captured {
		return nil, invalidFrame
	}
	im := image.NewRGBA(image.Rect(0, 0, width, height))
	for i := 0; i < len(raw); i += 4 {
		im.Pix[i], im.Pix[i+1], im.Pix[i+2], im.Pix[i+3] = raw[i+2], raw[i+1], raw[i], 255
	}
	return im, ""
}
