package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"octact/core/app"
	"octact/core/ports"
)

// Slots are from the stable COM interfaces in WebView2 1.0.3537.50.
// Go's Windows syscall backend implements both AMD64 and ARM64 ABIs.
type webCOM struct{ table *[80]uintptr }

//go:uintptrescapes
func (p *webCOM) call(index int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(p.table[index], append([]uintptr{uintptr(unsafe.Pointer(p))}, args...)...)
	return r
}

func (p *webCOM) get(index int) *webCOM {
	var v *webCOM
	if p.call(index, uintptr(unsafe.Pointer(&v))) != 0 {
		return nil
	}
	return v
}

var ole32 = syscall.NewLazyDLL("ole32.dll")

func (p *webCOM) text(index int) string {
	var v *uint16
	if p.call(index, uintptr(unsafe.Pointer(&v))) != 0 || v == nil {
		return ""
	}
	defer ole32.NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(v)))
	var n int
	for ; n <= 65537; n++ {
		if *(*uint16)(unsafe.Add(unsafe.Pointer(v), n*2)) == 0 {
			return syscall.UTF16ToString(unsafe.Slice(v, n))
		}
	}
	return ""
}

// Callback objects are held by the STA until the controller shuts down.
type webHandler struct {
	table  *[4]uintptr
	invoke func(uintptr, *webCOM)
}

var webCallbacks = [4]uintptr{
	syscall.NewCallback(func(self *webHandler, iid uintptr, out **webHandler) uintptr { *out = self; return 0 }),
	syscall.NewCallback(func(self *webHandler) uintptr { return 2 }),
	syscall.NewCallback(func(self *webHandler) uintptr { return 1 }),
	syscall.NewCallback(func(self *webHandler, first uintptr, args *webCOM) uintptr { self.invoke(first, args); return 0 }),
}

func (s *webSurface) StartupStage(value string) { s.stage.Store(value) }

const (
	deliverBatchLimit = 16
	deliverQueueCap   = 256
	deliverMessage    = 0x8051
	deliverWatchdog   = 0x8053
	deliverContinue   = 0x8054
)

type deliveryKind uint8

const (
	replyDelivery deliveryKind = iota
	captionDelivery
	cornersDelivery
	inboundDelivery
	updateDelivery
	preferencesDelivery
	// One pending message per non-reply kind.
	snapshotKinds = int(preferencesDelivery)
)

type delivery struct {
	message  string
	kind     deliveryKind
	revision uint64
}

// Only complete snapshots may replace an earlier pending notification.
// The desktop JSON encoder sorts object keys, so skip parsing large RPC
// results (first key "id" or "error") on the normal path.
func classifyDelivery(message string) delivery {
	item := delivery{message: message}
	switch message {
	case "window:normal", "window:maximized":
		item.kind = captionDelivery
	case "window:rounded:css":
		item.kind = cornersDelivery
	default:
		if !strings.HasPrefix(message, "{") || strings.HasPrefix(message, `{"id":`) || strings.HasPrefix(message, `{"error":`) {
			return item
		}
		var event struct {
			Event  string
			ID     string
			Result struct{ Revision uint64 }
		}
		if json.Unmarshal([]byte(message), &event) == nil && event.ID == "" {
			switch event.Event {
			case "window:inbound":
				item.kind = inboundDelivery
			case "window:preferences":
				item.kind, item.revision = preferencesDelivery, event.Result.Revision
			case "window:update":
				item.kind, item.revision = updateDelivery, event.Result.Revision
			}
		}
	}
	return item
}

type webSurface struct {
	startupPipe           syscall.Handle
	tray                  notificationArea
	frame                 *ports.WindowState
	resources             string
	stage                 atomic.Value
	profile               string
	ctx                   context.Context
	hwnd                  uintptr
	env, controller, view *webCOM
	callbacks             []*webHandler
	deliverMu             sync.Mutex
	deliverQueue          []delivery
	preferencesRevision   uint64
	deliverPosted         bool
	deliverClosed         bool
	deliverDraining       bool
	postWake              func() bool
	failure               error
	received              bool
	light                 bool
	lastState             string
	corners               windowCorners
}

func (s *webSurface) callback(f func(uintptr, *webCOM)) uintptr {
	h := &webHandler{&webCallbacks, f}
	s.callbacks = append(s.callbacks, h)
	return uintptr(unsafe.Pointer(h))
}

func (s *webSurface) on(p *webCOM, index int, f func(*webCOM)) bool {
	var token int64
	return p.call(index, s.callback(func(_ uintptr, args *webCOM) { f(args) }), uintptr(unsafe.Pointer(&token))) == 0
}

func (s *webSurface) closeDeliveriesLocked() {
	s.deliverClosed = true
	s.deliverQueue = nil
	s.deliverPosted = false
}

func (s *webSurface) closeDeliveries() {
	s.deliverMu.Lock()
	s.closeDeliveriesLocked()
	s.deliverMu.Unlock()
}

func (s *webSurface) deliveryStoppedLocked() bool {
	if s.tray.force.Load() || s.ctx != nil && s.ctx.Err() != nil {
		s.closeDeliveriesLocked()
	}
	return s.deliverClosed
}

// PostMessageW is asynchronous. A failed post leaves the queue eligible for
// the STA's independent WM_TIMER wake, even if no other reply ever arrives.
func (s *webSurface) scheduleDeliveryLocked() {
	if s.deliverPosted || s.deliverDraining || len(s.deliverQueue) == 0 {
		return
	}
	if s.postWake != nil {
		s.deliverPosted = s.postWake()
	} else if s.hwnd != 0 {
		s.deliverPosted = win("PostMessageW", s.hwnd, deliverMessage, 0, 0) != 0
	}
}

// AdmitRequest runs serially on the STA, before dispatch. Reserve room
// for all unfinished workers and four independent snapshot classes. The
// last admitted call can also produce one synchronous validation reply.
func (s *webSurface) AdmitRequest() bool {
	s.deliverMu.Lock()
	defer s.deliverMu.Unlock()
	if s.deliveryStoppedLocked() {
		return false
	}
	if len(s.deliverQueue) < deliverQueueCap-app.DesktopConcurrency-snapshotKinds {
		return true
	}

	// Make room for the authenticated ERR_BUSY without waiting for the
	// pump. Post through the first queued RPC (at most four snapshots and
	// one reply), so repeated refusals preserve FIFO and cannot grow the
	// backlog even if the snapshots are immediately replaced.
	outer := s.deliverDraining
	s.deliverDraining = true
	for range snapshotKinds + 1 {
		if s.deliveryStoppedLocked() || len(s.deliverQueue) == 0 || s.postNextLocked() == replyDelivery {
			break
		}
	}
	s.deliverDraining = outer
	return false
}

// WebView2 posts asynchronously. Never hold the queue lock across COM.
func (s *webSurface) postNextLocked() deliveryKind {
	item := s.deliverQueue[0]
	s.deliverQueue[0] = delivery{}
	s.deliverQueue = s.deliverQueue[1:]
	s.deliverMu.Unlock()
	if s.view.call(33, uintptr(unsafe.Pointer(wideText(item.message)))) != 0 {
		s.fail()
	}
	s.deliverMu.Lock()
	return item.kind
}

// Deliver never waits for space on the STA. Replies keep their completion
// order. Move replacement snapshots to the tail so a newer inbound event
// cannot be overtaken by an intervening settings reply.
func (s *webSurface) Deliver(message string) {
	item := classifyDelivery(message)
	s.deliverMu.Lock()
	defer s.deliverMu.Unlock()
	if s.deliveryStoppedLocked() {
		return
	}
	if item.kind == preferencesDelivery {
		if item.revision <= s.preferencesRevision {
			return
		}
		s.preferencesRevision = item.revision
	}
	if item.kind != replyDelivery {
		for i, queued := range s.deliverQueue {
			if queued.kind != item.kind {
				continue
			}
			if item.revision < queued.revision {
				return
			}
			copy(s.deliverQueue[i:], s.deliverQueue[i+1:])
			s.deliverQueue[len(s.deliverQueue)-1] = item
			return
		}
	}
	s.deliverQueue = append(s.deliverQueue, item)
	if len(s.deliverQueue) == 1 {
		s.scheduleDeliveryLocked()
	}
}

// WM_TIMER is lower priority than input and painting. Yield to it between
// batches instead of continuously reposting a higher priority window message.
// The independent watchdog also covers a failed continuation or quit post.
func (s *webSurface) deliveryMessage(m nativeMessage) bool {
	switch {
	case m.kind == deliverMessage:
	case m.kind == 0x113 && m.wp == deliverContinue:
		win("KillTimer", s.hwnd, deliverContinue)
	case m.kind == 0x113 && m.wp == deliverWatchdog:
		if s.tray.force.Load() {
			s.closeDeliveries()
			return s.trayEvent(nativeMessage{kind: trayQuit})
		}
		s.deliverMu.Lock()
		needed := !s.deliverPosted && len(s.deliverQueue) > 0
		s.deliverMu.Unlock()
		if !needed {
			return true
		}
	default:
		return false
	}
	s.drainDeliveries()
	return true
}

// The window thread alone owns the COM interface and the draining flag.
// A nested message loop during a COM call must not overtake this batch.
func (s *webSurface) drainDeliveries() {
	s.deliverMu.Lock()
	if s.deliverDraining {
		// A nested pump may have consumed a pending post or continuation.
		// Allow the independent watchdog to wake the remaining queue.
		s.deliverPosted = false
		s.deliverMu.Unlock()
		return
	}
	s.deliverPosted = false
	if s.deliveryStoppedLocked() || !s.received || s.view == nil || len(s.deliverQueue) == 0 {
		s.deliverMu.Unlock()
		return
	}
	s.deliverDraining = true
	n := min(len(s.deliverQueue), deliverBatchLimit)
	for range n {
		if s.deliveryStoppedLocked() {
			break
		}
		s.postNextLocked()
	}
	s.deliverDraining = false
	if !s.deliveryStoppedLocked() && len(s.deliverQueue) > 0 && s.hwnd != 0 {
		s.deliverPosted = win("SetTimer", s.hwnd, deliverContinue, 10, 0) != 0
	}
	s.deliverMu.Unlock()
}

func (s *webSurface) resize() {
	if s.controller == nil {
		return
	}
	var rect winRect
	win("GetClientRect", s.hwnd, uintptr(unsafe.Pointer(&rect)))
	edge := s.edge()
	rect.l, rect.t = edge, edge
	rect.r, rect.b = max(edge, rect.r-edge), max(edge, rect.b-edge)
	if runtime.GOARCH == "arm64" {
		pair := *(*[2]uintptr)(unsafe.Pointer(&rect))
		s.controller.call(6, pair[0], pair[1])
	} else {
		s.controller.call(6, uintptr(unsafe.Pointer(&rect)))
	}
}

const documentURL = "https://octact.invalid/index.html"

func (s *webSurface) fail() {
	s.closeDeliveries()
	s.failure = errors.New("ERR_UNAVAILABLE · WebView2")
	win("PostQuitMessage", 1)
}

// Set the initial surface before navigation, scoped to this controller. The
// node already serves requests, so process-wide overrides would leak to jobs.
func (s *webSurface) setControllerBackground() bool {
	iid := syscall.GUID{Data1: 0xc979903e, Data2: 0xd4ca, Data3: 0x4228, Data4: [8]byte{0x92, 0xeb, 0x47, 0xee, 0x3f, 0xa9, 0x6e, 0xab}}
	var controller2 *webCOM
	if s.controller.call(0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&controller2))) != 0 || controller2 == nil {
		return false
	}
	defer controller2.call(2)
	// ICoreWebView2Controller2::put_DefaultBackgroundColor receives the four
	// bytes A, R, G, B by value. COLORREF already has R in the low byte.
	return controller2.call(27, s.backgroundColor()<<8|0xff) == 0
}

func (s *webSurface) configure(html []byte, receive func(string)) bool {
	v := s.controller.get(25)
	if v == nil {
		return false
	}
	s.view = v
	settings := v.get(3)
	if settings == nil {
		return false
	}
	defer settings.call(2)
	if !enableCaption(settings) {
		return false
	}
	// Script dialogs, status bar, devtools, context menus, host objects, error pages.
	for _, slot := range []int{8, 10, 12, 14, 16, 20} {
		if settings.call(slot, 0) != 0 {
			return false
		}
	}
	iid := syscall.GUID{Data1: 0x20d02d59, Data2: 0x6df2, Data3: 0x42dc, Data4: [8]byte{0xbd, 6, 0xf9, 0x8a, 0x69, 0x4b, 0x13, 2}}
	var v4 *webCOM
	if v.call(0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&v4))) != 0 || v4 == nil {
		return false
	}
	defer v4.call(2)
	navigation, served := false, false
	guard := func(args *webCOM) {
		if navigation || args.text(3) != documentURL {
			args.call(8, 1)
			return
		}
		navigation = true
	}
	resource := func(args *webCOM) {
		req := args.get(3)
		if req == nil {
			s.fail()
			return
		}
		defer req.call(2)
		var stream uintptr
		status, reason := uintptr(403), "Denied"
		if !served && req.text(3) == documentURL {
			served = true
			stream, _, _ = syscall.NewLazyDLL("shlwapi.dll").NewProc("SHCreateMemStream").Call(uintptr(unsafe.Pointer(&html[0])), uintptr(len(html)))
			if stream == 0 {
				s.fail()
				return
			}
			status, reason = 200, "OK"
		}
		var response *webCOM
		headers := "Content-Type: text/html; charset=utf-8\r\nCache-Control: no-store\r\nX-Content-Type-Options: nosniff\r\nContent-Security-Policy: frame-ancestors 'none'"
		if s.env.call(4, stream, status, uintptr(unsafe.Pointer(wideText(reason))), uintptr(unsafe.Pointer(wideText(headers))), uintptr(unsafe.Pointer(&response))) != 0 || response == nil {
			s.fail()
			return
		}
		defer response.call(2)
		if args.call(5, uintptr(unsafe.Pointer(response))) != 0 {
			s.fail()
		}
	}
	// ICoreWebView2.WebMessageReceived only receives main document posts.
	// No CoreWebView2Frame message receiver is registered.
	return s.on(v4, 75, func(a *webCOM) { a.call(5, 1) }) &&
		s.on(v, 7, guard) && s.on(v, 17, func(a *webCOM) { a.call(8, 1) }) &&
		s.on(v, 44, func(a *webCOM) { a.call(6, 1) }) && s.on(v, 23, func(a *webCOM) { a.call(7, 2) }) &&
		s.on(v, 25, func(*webCOM) { s.fail() }) &&
		v.call(57, uintptr(unsafe.Pointer(wideText("*"))), 0) == 0 && s.on(v, 55, resource) &&
		s.on(v, 34, func(a *webCOM) {
			if served && a.text(3) == documentURL && v.text(4) == documentURL {
				if !s.received {
					s.StartupStage("webview-bridge")
					s.received = true
					s.captionState()
					s.deliverMu.Lock()
					s.scheduleDeliveryLocked()
					s.deliverMu.Unlock()
				}
				receive(a.text(5))
			}
		}) && v.call(5, uintptr(unsafe.Pointer(wideText(documentURL)))) == 0
}

func (s *webSurface) Run(ctx context.Context, html []byte, receive func(string)) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s.StartupStage("loader")
	s.ctx = ctx
	dll := filepath.Join(s.resources, "WebView2Loader.dll")
	if _, e := app.VerifiedResource(dll, app.NativeHash); e != nil {
		return e
	}
	loader, e := syscall.LoadDLL(dll)
	if e != nil {
		return errors.New("ERR_UNAVAILABLE · WebView2Loader")
	}
	defer loader.Release()
	s.StartupStage("webview-runtime")
	version, err := loader.FindProc("GetAvailableCoreWebView2BrowserVersionString")
	if err != nil {
		return errors.New("ERR_UNAVAILABLE · WebView2Loader")
	}
	var installed *uint16
	status, _, _ := version.Call(0, uintptr(unsafe.Pointer(&installed)))
	if installed != nil {
		defer ole32.NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(installed)))
	}
	if status != 0 || installed == nil {
		return errors.New("ERR_UNAVAILABLE · WebView2 Runtime")
	}
	create, e := loader.FindProc("CreateCoreWebView2EnvironmentWithOptions")
	if e != nil {
		return e
	}
	s.StartupStage("com")
	hr, _, _ := ole32.NewProc("CoInitializeEx").Call(0, 2)
	if hr > 1 {
		return errors.New("ERR_UNAVAILABLE · COM")
	}
	defer ole32.NewProc("CoUninitialize").Call()
	if err := ctx.Err(); err != nil {
		return err
	}
	s.StartupStage("window-create")
	dpi := max(96, win("GetDpiForSystem"))
	s.light = s.frame.Theme == "light" || s.frame.Theme == "system" && lightPreference("AppsUseLightTheme")
	s.hwnd = workbenchWindow(uintptr(s.frame.Width)*dpi/96, uintptr(s.frame.Height)*dpi/96)
	if s.hwnd == 0 {
		return os.ErrPermission
	}
	defer win("DestroyWindow", s.hwnd)
	defer s.closeDeliveries()
	defer context.AfterFunc(ctx, s.ForceQuit)()
	s.StartupStage("window-frame")
	if win("SetTimer", s.hwnd, deliverWatchdog, 500, 0) == 0 {
		return errors.New("ERR_UNAVAILABLE · WebView2 delivery timer")
	}
	defer win("KillTimer", s.hwnd, deliverWatchdog)
	defer win("KillTimer", s.hwnd, deliverContinue)
	restore := s.installFrame(func(m nativeMessage) bool {
		if s.deliveryMessage(m) {
			return true
		}
		switch m.kind {
		case 5:
			if m.wp != 1 { // Ignore SIZE_MINIMIZED's zero bounds.
				s.syncCorners()
				s.resize()
			}
		case 7:
			if s.controller != nil {
				s.controller.call(12, 0)
			}
		case trayQuit:
			s.closeDeliveries()
		}
		return s.trayEvent(m)
	})
	if restore == nil {
		return os.ErrPermission
	}
	defer restore()
	s.tray.taskbarCreated = win("RegisterWindowMessageW", uintptr(unsafe.Pointer(wideText("TaskbarCreated"))))
	s.refreshTray()
	defer s.removeTray()
	win("SetWindowPos", s.hwnd, 0, 0, 0, 0, 0, 0x37)
	if s.frame.Background && s.TraySupported() {
		s.tray.hidden = true
	} else if s.frame.Maximized {
		win("ShowWindow", s.hwnd, 3)
	} else {
		win("ShowWindow", s.hwnd, 5)
	}
	s.StartupStage("webview-environment")
	onController := s.callback(func(hr uintptr, c *webCOM) {
		if hr != 0 || c == nil {
			s.fail()
			return
		}
		s.StartupStage("webview-configure")
		c.call(1)
		s.controller = c
		if !s.setControllerBackground() || !s.configure(html, receive) {
			s.fail()
			return
		}
		s.resize()
		c.call(4, 1)
	})
	onEnvironment := s.callback(func(hr uintptr, env *webCOM) {
		if hr != 0 || env == nil {
			s.fail()
			return
		}
		s.StartupStage("webview-controller")
		env.call(1)
		s.env = env
		if env.call(3, s.hwnd, onController) != 0 {
			s.fail()
		}
	})
	hr, _, _ = create.Call(0, uintptr(unsafe.Pointer(wideText(s.profile))), 0, onEnvironment)
	if hr != 0 {
		return errors.New("ERR_UNAVAILABLE · WebView2 Runtime")
	}
	deadline := time.AfterFunc(30*time.Second, func() { win("PostMessageW", s.hwnd, 0x8052, 0, 0) })
	defer deadline.Stop()
	var msg nativeMessage
	for {
		r := win("GetMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) < 0 {
			s.failure = errors.New("ERR_UNAVAILABLE · Windows")
			break
		}
		if r == 0 {
			break
		}
		if msg.kind == 0x8052 && !s.received {
			s.fail()
			break
		}
		win("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
		win("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
	}
	s.closeDeliveries()
	if s.controller != nil {
		s.controller.call(24)
		s.controller.call(2)
	}
	if s.view != nil {
		s.view.call(2)
	}
	if s.env != nil {
		s.env.call(2)
	}
	runtime.KeepAlive(s.callbacks)
	return s.failure
}

func (s *webSurface) Configure(state *ports.WindowState) { s.frame = state }

func lightPreference(name string) bool {
	var value uint32
	size := uint32(4)
	r, _, _ := syscall.NewLazyDLL("advapi32.dll").NewProc("RegGetValueW").Call(
		uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(wideText("Software\\Microsoft\\Windows\\CurrentVersion\\Themes\\Personalize"))),
		uintptr(unsafe.Pointer(wideText(name))), 16, 0, uintptr(unsafe.Pointer(&value)), uintptr(unsafe.Pointer(&size)))
	return r != 0 || value != 0
}

func (s *webSurface) savePlacement() {
	var p struct {
		size, flags, show uint32
		points            [4]int32
		normal            winRect
	}
	p.size = uint32(unsafe.Sizeof(p))
	if win("GetWindowPlacement", s.hwnd, uintptr(unsafe.Pointer(&p))) != 0 {
		s.frame.Width = max(720, int((p.normal.r-p.normal.l)*96/s.dpi()))
		s.frame.Height = max(480, int((p.normal.b-p.normal.t)*96/s.dpi()))
		s.frame.Maximized = p.show == 3 || p.flags&2 != 0
	}
}
