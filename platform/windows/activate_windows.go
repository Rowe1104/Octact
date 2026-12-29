package main

import (
	"context"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"octact/core/ports"
)

const (
	notFocused       ports.GUIError = "ERR_WINDOW_NOT_FOCUSED"
	activationBudget                = 1500 * time.Millisecond
	patternBudget                   = 3500 * time.Millisecond
	// The synchronous setter took just over 2 s in isolation. Reserve
	// 2.1 s for it and two 250 ms observation windows before dispatch.
	minPatternRemaining = 2600 * time.Millisecond
)

type activationSample struct {
	window    ports.Window
	front     uintptr
	maximized bool
	focus     uintptr
	input     foregroundInput
	cursor    cursorPoint
	cursorOK  bool
}

type activationIO struct {
	sample           func() (activationSample, ports.GUIError)
	restore, request func() bool
	// Call check exactly once immediately before the synchronous setter.
	// A successful check is the last point at which we can decline delivery.
	reapply func(check func() ports.GUIError) ports.GUIError
	// Offer a separate observation, never a continuation of the action.
	offer func(activationSample) string
}

// The caller waits synchronously in COM. Keep the existing read-only Win32
// checks running so a transient third window or popup cannot be overlooked
// just because the original window is back when the setter returns.
// Only the watcher calls read until the returned function joins it.
func watchPattern(read func() ports.GUIError) func() ports.GUIError {
	stop := make(chan struct{})
	done := make(chan ports.GUIError, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				done <- ""
				return
			case <-ticker.C:
				if e := read(); e != "" {
					done <- e
					return
				}
			}
		}
	}()
	return func() ports.GUIError {
		close(stop)
		return <-done
	}
}

// One authorized recovery, never a wrapper around an input operation. A
// changed foreground, including loss after a transient success, is terminal.
func recoverForeground(ctx context.Context, before, target uintptr, io activationIO, report *ports.ActionReport) (result ports.GUIError) {
	report.ActivationStage = "target"
	report.Method = "win32.GetForegroundWindow"
	if before == 0 || target == 0 {
		return foregroundChanged
	}
	start := time.Now()
	limit := func(budget time.Duration) time.Time {
		end := start.Add(budget)
		if d, ok := ctx.Deadline(); ok && d.Before(end) {
			return d
		}
		return end
	}
	until := limit(activationBudget)
	deadline := func() ports.GUIError {
		if ctx.Err() == context.Canceled {
			return "ERR_CANCELLED"
		}
		if ctx.Err() != nil || !time.Now().Before(until) {
			return "ERR_TIMEOUT"
		}
		return ""
	}
	var s activationSample
	// A restore may change geometry. Pin the resulting layout before the
	// first foreground request and check every background sample thereafter.
	var pinned *activationSample
	submitted := false
	var idle idleObservation
	seen := before == target
	read := func() ports.GUIError {
		if e := deadline(); e != "" {
			return e
		}
		var e ports.GUIError
		s, e = io.sample()
		if d := deadline(); d != "" {
			return d
		}
		if e != "" {
			return e
		}
		if e := idle.observe(s, before, target); e != "" {
			return e
		}
		// Reasserting a maximized state must preserve the original layout,
		// even on the first sample that reports the target in front.
		if pinned != nil && (submitted || s.front != target) &&
			(s.maximized != pinned.maximized || s.window.Minimized || !sameInputTarget(pinned.window, s.window)) {
			return staleGUI
		}
		if s.front == target {
			seen = true
		} else if seen || s.front != before {
			return foregroundChanged
		}
		return ""
	}
	ready := func() bool {
		return s.front == target && !s.window.Minimized && s.focus != 0 && s.window.Client.Width > 0 && s.window.Client.Height > 0
	}
	observe := func() ports.GUIError {
		end := time.Now().Add(250 * time.Millisecond)
		for {
			if e := read(); e != "" {
				return e
			}
			if ready() || !time.Now().Before(end) {
				return ""
			}
			select {
			case <-ctx.Done():
				return deadline()
			case <-time.After(min(50*time.Millisecond, time.Until(end), time.Until(until))):
			}
		}
	}
	verify := func() ports.GUIError {
		report.ActivationStage = "verify"
		if !ready() {
			return notFocused
		}
		prior := s
		if e := read(); e != "" {
			return e
		}
		if !ready() || prior.focus != s.focus {
			return notFocused
		}
		if !sameInputTarget(prior.window, s.window) || prior.maximized != s.maximized {
			return staleGUI
		}
		report.Activated = &s.window
		report.Delivery = "foreground"
		report.Verification = "verified"
		return ""
	}
	if e := read(); e != "" {
		return e
	}
	originallyMaximized := s.maximized && !s.window.Minimized
	if s.window.Minimized {
		report.ActivationStage = "restore"
		report.Method = "win32.ShowWindowAsync"
		if !io.restore() {
			return foregroundDenied
		}
		if e := observe(); e != "" {
			return e
		}
		if s.window.Minimized {
			return notFocused
		}
	}
	if seen {
		if !ready() {
			report.ActivationStage = "verify"
			if e := observe(); e != "" {
				return e
			}
		}
		return verify()
	}
	request := func(stage string) ports.GUIError {
		if e := deadline(); e != "" {
			return e
		}
		report.ActivationStage = stage
		report.Method = "win32.SetForegroundWindow"
		// SetForegroundWindow has no documented denial reason. A zero
		// return is not proof of a permission error, and a nonzero return
		// cannot establish lasting focus. Both require the same readback.
		io.request()
		return observe()
	}
	layout := s
	pinned = &layout
	if e := request("request"); e != "" {
		return e
	}
	if seen {
		return verify()
	}
	// A second request requires a successful provider transition on the
	// exact maximized window. Never normalize a snapped window or retry a denial.
	if !originallyMaximized || !layout.maximized {
		return notFocused
	}
	if e := deadline(); e != "" {
		return e
	}
	report.ActivationStage = "window_pattern"
	report.Method = "uia.WindowPattern"
	until = limit(patternBudget)
	if time.Until(until) < minPatternRemaining {
		return "ERR_TIMEOUT"
	}
	// COM may take effect before it returns and cannot be abandoned on
	// cancellation. Failures after submission cannot promise no effect.
	defer func() {
		if !submitted {
			return
		}
		// Preserve a completed observation of an unchanged foreground.
		unchanged := result == notFocused && !seen && report.ActivationStage == "final_request"
		if deadline() == "" && (result == "" || unchanged) {
			return
		}
		report.Activated = nil
		report.Verification = "unverified"
		report.Delivery = "unknown"
		if deadline() != "" {
			report.ForegroundCheck = ""
		}
		result = "ERR_OUTCOME_UNKNOWN"
	}()
	var join func() ports.GUIError
	err := io.reapply(func() ports.GUIError {
		if e := read(); e != "" {
			return e
		}
		if seen {
			return notFocused
		}
		if time.Until(until) < minPatternRemaining {
			return "ERR_TIMEOUT"
		}
		submitted = true
		if io.offer != nil {
			idle.arm(s)
		}
		join = watchPattern(read)
		return ""
	})
	if join != nil {
		if e := join(); e != "" {
			return e
		}
	}
	idle.watching = false
	if e := deadline(); e != "" {
		return e
	}
	if err != "" {
		if !submitted && err == notFocused && seen {
			return verify()
		}
		return err
	}
	if !submitted {
		return unavailableGUI
	}
	if e := observe(); e != "" {
		return e
	}
	// A recent stamp during the setter already vetoed activation success
	// and all further dispatch. Only collect evidence for an explicit wait.
	if idle.pending {
		if ready() && read() == "" && ready() && deadline() == "" {
			report.ForegroundCheck = io.offer(s)
		}
		return "ERR_OUTCOME_UNKNOWN"
	}
	if seen {
		return verify()
	}
	// The provider may have taken seconds. Revalidate immediately before
	// the existing final request, and never redirect a changed foreground.
	if e := read(); e != "" {
		return e
	}
	if seen {
		return verify()
	}
	if e := request("final_request"); e != "" {
		return e
	}
	if !seen {
		return notFocused
	}
	return verify()
}

type guiThreadInfo struct {
	size, flags                               uint32
	active, focus, capture, menu, move, caret uintptr
	rect                                      winRect
}

func foregroundThread() (guiThreadInfo, bool) {
	var state guiThreadInfo
	state.size = uint32(unsafe.Sizeof(state))
	ok := win("GetGUIThreadInfo", 0, uintptr(unsafe.Pointer(&state))) != 0
	return state, ok
}

// Never restore an owner underneath a visible enabled popup or redirect
// to it. Check again after the potentially blocking WM_NULL probe.
func activationBlocked(h uintptr) bool {
	popup := win("GetWindow", h, 6) // GW_ENABLEDPOPUP
	return win("IsWindowEnabled", h) == 0 || popup != 0 && popup != h && win("IsWindowVisible", popup) != 0
}

// Bind the same top-level HWND, PID, desktop, thread and owner throughout.
// Restoring a minimized window can legitimately change its bounds and DPI.
func (g *nativeGUI) activate(ctx context.Context, w ports.Window, report *ports.ActionReport, scope string) ports.GUIError {
	h := handleID(w.ID)
	before := win("GetForegroundWindow")
	beforePID := windowPID(before)
	beforeThread := win("GetWindowThreadProcessId", before, 0)
	thread := win("GetWindowThreadProcessId", h, 0)
	owner := win("GetWindow", h, 4) // GW_OWNER
	if _, e := targetWindow(w); e != "" {
		return e
	}
	if thread == 0 || owner != 0 && windowPID(owner) != uint32(w.PID) {
		return noWindow
	}
	sample := func(ctx context.Context) (activationSample, ports.GUIError) {
		var s activationSample
		if e := g.check(ctx, w.Session); e != "" {
			return s, e
		}
		if win("GetAncestor", h, 2) != h || win("GetWindowThreadProcessId", h, 0) != thread || win("GetWindow", h, 4) != owner || windowPID(h) != uint32(w.PID) {
			return s, noWindow
		}
		if !desktopNamedDefault(win("GetThreadDesktop", thread)) {
			return s, noSession
		}
		var cloaked uint32
		hr, _, _ := dwm.NewProc("DwmGetWindowAttribute").Call(h, 14, uintptr(unsafe.Pointer(&cloaked)), 4)
		if int32(hr) < 0 || cloaked != 0 {
			return s, noSession
		}
		if activationBlocked(h) {
			return s, "ERR_WINDOW_DISABLED"
		}
		if e := inputIntegrity(w.PID); e != "" {
			return s, e
		}
		// WM_NULL must return promptly even before Windows flags a hung window.
		var result uintptr
		if win("IsHungAppWindow", h) != 0 || win("SendMessageTimeoutW", h, 0, 0, 0, 0x23, 50, uintptr(unsafe.Pointer(&result))) == 0 {
			return s, "ERR_BUSY"
		}
		current, e := windowOf(h, w.Session)
		if e != "" {
			return s, e
		}
		if current.PID != w.PID || current.Title != w.Title || current.Elevated != w.Elevated {
			return s, noWindow
		}
		s.window = current
		s.maximized = win("IsZoomed", h) != 0
		s.front = win("GetForegroundWindow")
		state, ok := foregroundThread()
		if !ok || state.active != s.front {
			return s, foregroundChanged
		}
		if state.capture != 0 || state.menu != 0 || state.move != 0 || state.flags&0x1e != 0 {
			return s, "ERR_BUSY"
		}
		if s.front == before && (beforePID == 0 || windowPID(before) != beforePID || win("GetWindowThreadProcessId", before, 0) != beforeThread) {
			return s, foregroundChanged
		}
		if state.focus != 0 && win("GetAncestor", state.focus, 2) == h && windowPID(state.focus) == uint32(w.PID) {
			s.focus = state.focus
		}
		s.window.Foreground = s.front == h
		if s.input, e = foregroundStatus(s.front); e != "" {
			return s, e
		}
		s.cursorOK = win("GetPhysicalCursorPos", uintptr(unsafe.Pointer(&s.cursor))) != 0
		if activationBlocked(h) {
			return s, "ERR_WINDOW_DISABLED"
		}
		if windowPID(h) != uint32(w.PID) || win("GetWindowThreadProcessId", h, 0) != thread {
			return s, noWindow
		}
		return s, ""
	}
	var identity windowIdentity
	return recoverForeground(ctx, before, h, activationIO{
		sample:  func() (activationSample, ports.GUIError) { return sample(ctx) },
		restore: func() bool { return win("IsIconic", h) != 0 && win("ShowWindowAsync", h, 9) != 0 },
		request: func() bool { return win("SetForegroundWindow", h) != 0 },
		reapply: func(check func() ports.GUIError) ports.GUIError {
			identity = identifyWindow(h, w.PID, thread)
			return reapplyMaximized(h, w.PID, check)
		},
		offer: func(s activationSample) string {
			return g.offerForeground(scope, s, identity, sample)
		},
	}, report)
}

// UIAutomationClient.h: use WindowPattern only on the top-level element
// that still reports the same native handle, PID and maximized visual state.
func reapplyMaximized(h uintptr, pid int, check func() ports.GUIError) ports.GUIError {
	hr, _, _ := ole32.NewProc("CoInitializeEx").Call(0, 0)
	if int32(hr) < 0 {
		return unavailableGUI
	}
	defer ole32.NewProc("CoUninitialize").Call()
	uia, e := newAutomation(150, 200)
	if e != "" {
		return e
	}
	defer uia.release()
	// This client belongs only to this explicit activation and is never
	// shared with tree reads or semantic actions.
	if !uia.setAutoFocus(true) {
		return unavailableGUI
	}
	root := uia.get(6, h)
	if root == nil {
		return unavailableGUI
	}
	defer root.release()
	var native uintptr
	if !root.call(36, uintptr(unsafe.Pointer(&native))) || native != h || root.number(20) != int32(pid) {
		return noWindow
	}
	return reapplyWindowPattern(root, check)
}

func reapplyWindowPattern(root *automation, check func() ports.GUIError) ports.GUIError {
	// GetCurrentPattern returns IUnknown. Request IUIAutomationWindowPattern
	// explicitly before using its visual and interaction state slots.
	iid := syscall.GUID{Data1: 0x0faef453, Data2: 0x9208, Data3: 0x43ef, Data4: [8]byte{0xbb, 0xb2, 0x3b, 0x48, 0x51, 0x77, 0x86, 0x4f}}
	var pattern *automation
	if !root.call(14, 10009, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&pattern))) || pattern == nil {
		return unavailableGUI
	}
	defer pattern.release()
	switch pattern.number(11) {
	case 0, 2: // Running or ReadyForUserInteraction
	case 3:
		return "ERR_WINDOW_DISABLED"
	default:
		return "ERR_BUSY"
	}
	if pattern.number(10) != 1 {
		return staleGUI
	}
	if e := check(); e != "" {
		return e
	}
	if !pattern.call(5, 1) {
		return foregroundDenied
	}
	return ""
}
