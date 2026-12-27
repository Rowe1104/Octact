package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"octact/core/app"
	"octact/core/ports"
)

// The indicator reports only the startup boundary that failed. No pipe
// contents, identity information or operating system messages leave it.
type indicatorExit int

const (
	indicatorParent indicatorExit = 61 + iota
	indicatorStop
	indicatorWindow
	indicatorVisible
	indicatorTray
	indicatorWatch
	indicatorTrayCOM
	indicatorBitmap
	indicatorIcon
	indicatorIconInfo
	indicatorTrayWindow
	indicatorNoTaskbar
	indicatorTrayTimeout
	indicatorTrayDenied
	indicatorVersion
	indicatorModify
	indicatorTaskbarEvent
	indicatorTrayReceiver
	indicatorTrayConfigure
	indicatorSubscribe
	indicatorReceipt
)

func (s indicatorExit) Error() string {
	switch s {
	case indicatorParent:
		return "bar-parent"
	case indicatorStop:
		return "bar-stop"
	case indicatorWindow:
		return "bar-window"
	case indicatorVisible:
		return "bar-not-visible"
	case indicatorTray:
		return "tray-add"
	case indicatorWatch:
		return "bar-watch"
	case indicatorSubscribe:
		return "bar-subscribe"
	case indicatorReceipt:
		return "bar-await-notice"
	case indicatorTrayCOM:
		return "tray-com"
	case indicatorBitmap:
		return "tray-bitmap"
	case indicatorIcon:
		return "tray-icon"
	case indicatorIconInfo:
		return "tray-icon-info"
	case indicatorTrayWindow:
		return "tray-window"
	case indicatorNoTaskbar:
		return "tray-no-taskbar"
	case indicatorTrayTimeout:
		return "tray-add-timeout"
	case indicatorTrayDenied:
		return "tray-add-denied"
	case indicatorVersion:
		return "tray-version"
	case indicatorModify:
		return "tray-modify"
	case indicatorTrayReceiver:
		return "tray-receiver"
	case indicatorTrayConfigure:
		return "tray-configure"
	case indicatorTaskbarEvent:
		return "tray-taskbar-event"
	default:
		return "bar-exit"
	}
}

type registration struct {
	ID, Nonce string
	Parent    int
	Progress  bool
}

// The child emits only fixed phase numbers on a private inherited pipe.
// Progress helps diagnose watchdog expiry. It never authorizes a dispatch.
func (s *webSurface) readBarProgress(r *os.File) {
	defer r.Close()
	var step [1]byte
	for range 16 {
		if _, err := io.ReadFull(r, step[:]); err != nil {
			return
		}
		phase := indicatorExit(step[0])
		s.barProgress.Store(phase.Error())
		if phase == indicatorReceipt {
			return
		}
	}
}

func (h platform) StartIndicator(ctx context.Context, id string) (ports.IndicatorCreds, ports.NativeIndicatorVerifier, <-chan struct{}, error) {
	var c ports.IndicatorCreds
	if h.startup != nil {
		h.startup.barProgress.Store("bar-session")
	}
	self, e := h.IPC("").CurrentIdentity()
	if e != nil || self.SessionID == 0 || h.Desktop() != "windows" {
		return c, nil, nil, os.ErrPermission
	}
	if h.startup != nil {
		h.startup.barProgress.Store("bar-image")
	}
	path, e := os.Executable()
	if e != nil {
		return c, nil, nil, e
	}
	image, e := os.ReadFile(path)
	if e != nil {
		return c, nil, nil, e
	}
	digest := sha256.Sum256(image)
	input, send, e := os.Pipe()
	if e != nil {
		return c, nil, nil, e
	}
	defer input.Close()
	defer send.Close()
	null, e := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if e != nil {
		return c, nil, nil, e
	}
	defer null.Close()
	output := null
	if h.startup != nil {
		h.startup.barProgress.Store("bar-spawn")
		reader, writer, err := os.Pipe()
		if err != nil {
			return c, nil, nil, err
		}
		defer writer.Close()
		output = writer
		go h.startup.readBarProgress(reader)
	}
	proc, e := os.StartProcess(path, []string{path, "indicator-host"}, &os.ProcAttr{Files: []*os.File{input, output, null}, Sys: &syscall.SysProcAttr{CreationFlags: 0x08000000}})
	if e != nil {
		return c, nil, nil, e
	}
	if h.startup != nil {
		h.startup.barProgress.Store("bar-bootstrap")
	}
	done := make(chan struct{})
	kill := context.AfterFunc(ctx, func() { _ = proc.Kill() })
	go func() {
		state, err := proc.Wait()
		if h.startup != nil && ctx.Err() == nil && err == nil && !state.Success() {
			h.startup.barFailure.Store(indicatorExit(state.ExitCode()).Error())
		}
		kill()
		close(done)
	}()
	var token [32]byte
	rand.Read(token[:])
	c = ports.IndicatorCreds{PID: proc.Pid, SessionID: self.SessionID, Generation: 1, ExpectedBinary: path, Instance: id, LaunchNonce: base64.RawURLEncoding.EncodeToString(token[:])}
	if e = json.NewEncoder(send).Encode(registration{ID: id, Nonce: c.LaunchNonce, Parent: os.Getpid(), Progress: h.startup != nil}); e != nil {
		proc.Kill()
		return c, nil, nil, e
	}
	return c, nativeIndicator{digest, 1}, done, nil
}

func runIndicator() (err error) {
	phase := indicatorParent
	defer func() {
		if err != nil && phase != 0 {
			err = phase
		}
	}()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var r registration
	if e := json.NewDecoder(io.LimitReader(os.Stdin, 1024)).Decode(&r); e != nil || r.Parent != os.Getppid() {
		return os.ErrPermission
	}
	progress := func(step indicatorExit) {
		if r.Progress {
			_, _ = os.Stdout.Write([]byte{byte(step)})
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	local := platform{}.IPC("")
	connect := func(ep ports.IPCEndpoint) (*app.LocalLink, error) {
		c, e := local.Dial(ctx, r.ID, ep)
		if e != nil {
			return nil, e
		}
		cfg := app.LocalConfig{Link: "A", Instance: r.ID, Endpoint: ep, Role: "desktop", Peer: "daemon", Authorize: func(peer ports.PeerIdentity, _ app.LocalRole) bool { return peer.PID == r.Parent }}
		if ep == ports.EndpointAPI {
			cfg.PrivateNonce = r.Nonce
		}
		return app.ConnectLocal(ctx, c, cfg)
	}
	phase = indicatorStop
	progress(phase)
	stop, e := connect(ports.EndpointStop)
	if e != nil {
		return e
	}
	defer stop.Close()
	// The notification area is a Shell client on this locked UI thread.
	phase = indicatorTrayCOM
	progress(phase)
	hr, _, _ := ole32.NewProc("CoInitializeEx").Call(0, 2|4)
	if hr > 1 {
		return os.ErrPermission
	}
	defer ole32.NewProc("CoUninitialize").Call()
	phase = indicatorWindow
	progress(phase)
	bar, e := createBar()
	if e != nil {
		return e
	}
	defer user.NewProc("DestroyWindow").Call(bar)
	// The indicator is a visible UI process, even when its console is suppressed.
	win("ShowWindow", bar, 8) // SW_SHOWNA
	win("UpdateWindow", bar)
	phase = indicatorVisible
	if !visible(bar) {
		return os.ErrPermission
	}
	phase = indicatorTaskbarEvent
	taskbar := win("RegisterWindowMessageW", uintptr(unsafe.Pointer(wideText("TaskbarCreated"))))
	if taskbar == 0 {
		return os.ErrPermission
	}
	phase = indicatorWindow
	recheck := make(chan struct{}, 1)
	urgent := make(chan struct{}, 1)
	handle := func(msg nativeMessage) bool {
		if msg.kind == uint32(taskbar) {
			select {
			case recheck <- struct{}{}:
			default:
			}
			return true
		}
		if !stopEvent(msg) {
			return false
		}
		select {
		case urgent <- struct{}{}:
		default:
		}
		return true
	}
	restore := subclass(bar, handle)
	if restore == nil {
		return os.ErrPermission
	}
	defer restore()

	// Keep the interactive, topmost BUTTON independent of the Shell's
	// callback window. A hidden top-level window on this same STA receives
	// both tray input and TaskbarCreated broadcasts through our message pump.
	phase = indicatorTrayReceiver
	progress(phase)
	receiver := trayReceiver()
	if receiver == 0 {
		return os.ErrPermission
	}
	defer win("DestroyWindow", receiver)
	unhook := subclass(receiver, handle)
	if unhook == nil {
		return os.ErrPermission
	}
	defer unhook()
	var tray trayIcon
	defer tray.remove()
	startup := func(wait time.Duration) indicatorExit {
		if result := pumpIndicator(urgent, wait); result != 0 {
			return result
		}
		if !visible(bar) {
			return indicatorVisible
		}
		return 0
	}
	abort := func() error {
		if phase == indicatorStop {
			return stopNow(ctx, stop)
		}
		return os.ErrPermission
	}
	progress(indicatorTray)
	// Explorer can still be registering the notification area at login.
	// Service the STA before registration and throughout the existing retry
	// budget. Neither a working queue nor TaskbarCreated proves registration.
	var wait time.Duration
	for attempt := 0; ; attempt++ {
		if phase = startup(wait); phase != 0 {
			return abort()
		}
		phase = tray.show(receiver, false)
		if phase == 0 {
			break
		}
		if !visible(bar) {
			phase = indicatorVisible
			return os.ErrPermission
		}
		if attempt >= 9 || (phase != indicatorTray && phase != indicatorNoTaskbar && phase != indicatorTrayTimeout) {
			return os.ErrPermission
		}
		wait = 100 * time.Millisecond
	}
	progress(indicatorWatch)
	var link *app.LocalLink
	wait = 0
	for range 40 {
		if phase = startup(wait); phase != 0 {
			return abort()
		}
		phase = indicatorWatch
		link, e = connect(ports.EndpointAPI)
		if e == nil {
			break
		}
		wait = 25 * time.Millisecond
	}
	if e != nil {
		return e
	}
	defer link.Close()
	if phase = startup(0); phase != 0 {
		return abort()
	}
	phase = indicatorSubscribe
	progress(phase)
	sub, e := link.Call(map[string]any{"op": "watch", "id": "bar"})
	if e != nil {
		return e
	}
	phase = 0
	progress(indicatorReceipt)
	events := make(chan map[string]any)
	go func() {
		defer close(events)
		for {
			event, e := sub.Receive(ctx)
			if e != nil {
				return
			}
			select {
			case events <- event.Message:
			case <-ctx.Done():
				return
			}
		}
	}()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	controlled := false
	var nextPulse time.Time
	for {
		select {
		case <-urgent:
			return stopNow(ctx, stop)
		case <-recheck:
			// A restarted Explorer loses registrations. Never acknowledge a
			// controlled interval with a missing notification icon.
			if failure := tray.show(receiver, controlled); failure != 0 {
				return failure
			}
		case <-link.Done():
			return nil
		case <-stop.Done():
			return os.ErrPermission
		case msg, ok := <-events:
			if !ok {
				return nil
			}
			label := "Octact   |   点击急停"
			next := msg["state"] == "controlled"
			if next || controlled {
				if failure := tray.show(receiver, next); failure != 0 {
					return failure
				}
			}
			controlled = next
			if controlled {
				label = fmt.Sprintf("受控中   %s   %s   |   急停", msg["source"], msg["method"])
			}
			if msg["state"] == "paused" {
				return nil
			}
			title, _ := syscall.UTF16PtrFromString(label)
			if ok, _, _ := user.NewProc("SetWindowTextW").Call(bar, uintptr(unsafe.Pointer(title))); ok == 0 {
				return os.ErrPermission
			}
			user.NewProc("UpdateWindow").Call(bar)
			if !visible(bar) {
				return os.ErrPermission
			}
			if msg["state"] == "controlled" {
				nextPulse = time.Now().Add(500 * time.Millisecond)
				if !pulse(bar) {
					return os.ErrPermission
				}
				if e = sub.Send(map[string]any{"op": "visible", "generation": msg["generation"]}); e != nil {
					return e
				}
			}
		case <-tick.C:
			if result := pumpIndicator(urgent, 0); result != 0 {
				return stopNow(ctx, stop)
			}
			if !visible(bar) {
				return os.ErrPermission
			}
			if controlled && time.Now().After(nextPulse) {
				if !pulse(bar) {
					return os.ErrPermission
				}
				nextPulse = time.Now().Add(500 * time.Millisecond)
			}
		}
	}
}

// pumpIndicator runs only on the indicator's locked STA. PeekMessage can
// dispatch a synchronous callback even when it returns FALSE. Check the
// stop latch after both forms of dispatch, before waiting or doing more work.
func pumpIndicator(urgent <-chan struct{}, wait time.Duration) indicatorExit {
	const (
		allInput  = 0x04ff // QS_ALLINPUT
		available = 4      // MWMO_INPUTAVAILABLE
	)
	deadline := time.Now().Add(wait)
	for {
		select {
		case <-urgent:
			return indicatorStop
		default:
		}
		var msg nativeMessage
		pending := win("PeekMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1)
		select {
		case <-urgent:
			return indicatorStop
		default:
		}
		if pending != 0 {
			if stopEvent(msg) {
				return indicatorStop
			}
			win("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
			win("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
			continue
		}
		left := time.Until(deadline)
		if left <= 0 {
			return 0
		}
		ms := uintptr((left + time.Millisecond - 1) / time.Millisecond)
		switch uint32(win("MsgWaitForMultipleObjectsEx", 0, 0, ms, allInput, available)) {
		case 0, 258: // queue activity or WAIT_TIMEOUT, drain once more
		default:
			return indicatorWindow
		}
	}
}

var user = syscall.NewLazyDLL("user32.dll")

func createBar() (uintptr, error) {
	class, _ := syscall.UTF16PtrFromString("BUTTON")
	label, _ := syscall.UTF16PtrFromString("Octact   |   点击急停")
	h, _, e := user.NewProc("CreateWindowExW").Call(0x88, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(label)), 0x90010000, 12, 12, 550, 48, 0, 0, 0, 0)
	if h == 0 {
		return 0, e
	}
	return h, nil
}
func visible(h uintptr) bool {
	v, _, _ := user.NewProc("IsWindowVisible").Call(h)
	if v == 0 {
		return false
	}
	// A locked or switched input desktop cannot confirm visibility.
	desk, _, _ := user.NewProc("OpenInputDesktop").Call(0, 0, 0x101)
	if desk == 0 {
		return false
	}
	defer user.NewProc("CloseDesktop").Call(desk)
	var name [64]uint16
	var size uint32
	ok, _, _ := user.NewProc("GetUserObjectInformationW").Call(desk, 2, uintptr(unsafe.Pointer(&name[0])), unsafe.Sizeof(name), uintptr(unsafe.Pointer(&size)))
	return ok != 0 && syscall.UTF16ToString(name[:]) == "Default"
}

// Pulse a small coral marker without affecting the emergency hit target.
func pulse(h uintptr) bool {
	dc, _, _ := user.NewProc("GetDC").Call(h)
	if dc == 0 {
		return false
	}
	defer user.NewProc("ReleaseDC").Call(h, dc)
	gdi := syscall.NewLazyDLL("gdi32.dll")
	brush, _, _ := gdi.NewProc("CreateSolidBrush").Call(0x5e3ff4)
	if brush == 0 {
		return false
	}
	defer gdi.NewProc("DeleteObject").Call(brush)
	user.NewProc("InvalidateRect").Call(h, 0, 0)
	user.NewProc("UpdateWindow").Call(h)
	radius := int32(5 + 3*(time.Now().UnixMilli()/500%2))
	rect := [4]int32{22 - radius, 24 - radius, 22 + radius, 24 + radius}
	ok, _, _ := user.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&rect)), brush)
	return ok != 0
}
