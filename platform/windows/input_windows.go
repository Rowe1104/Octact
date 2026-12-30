package main

import (
	"context"
	"math"
	"os"
	"runtime"
	"strings"
	"unicode/utf16"
	"unsafe"

	"octact/core/ports"
)

// INPUT has an 8-byte header and a 32-byte union on both supported ABIs.
type winInput struct {
	Kind, Pad                         uint32
	X, Y, Data, Flags, Time, Reserved uint32
	Extra                             uintptr
}

func keyInput(key, scan, flags uint32) winInput {
	return winInput{Kind: 1, X: key | scan<<16, Y: flags}
}
func virtualKey(key string) uint32 {
	switch strings.ToLower(key) {
	case "return":
		return 13
	case "escape", "esc":
		return 27
	case "space":
		return 32
	case "left":
		return 37
	case "right":
		return 39
	case "up":
		return 38
	case "down":
		return 40
	}
	if len(key) == 1 {
		k := key[0]
		if 'a' <= k && k <= 'z' {
			k -= 32
		}
		if 'A' <= k && k <= 'Z' || '0' <= k && k <= '9' {
			return uint32(k)
		}
	}
	for name, v := range map[string]uint32{"Ctrl": 17, "Shift": 16, "Alt": 18, "Meta": 91, "Enter": 13, "Escape": 27, "ArrowLeft": 37, "ArrowRight": 39, "ArrowUp": 38, "ArrowDown": 40, "Home": 36, "End": 35, "Backspace": 8, "Delete": 46, "Tab": 9, " ": 32, "PageDown": 34, "PageUp": 33} {
		if strings.EqualFold(name, key) {
			return v
		}
	}
	return 0
}
func keyboard(a ports.Action) ([]winInput, ports.GUIError) {
	var events []winInput
	if a.Action == "type_text" {
		for _, u := range utf16.Encode([]rune(a.Text)) {
			events = append(events, keyInput(0, uint32(u), 4), keyInput(0, uint32(u), 6))
		}
	} else {
		for _, k := range append(a.Modifiers, a.Key) {
			vk := virtualKey(k)
			if vk == 0 {
				return nil, "ERR_INVALID_PARAMS"
			}
			for _, down := range events {
				if down.X == vk {
					return nil, "ERR_INVALID_PARAMS"
				}
			}
			events = append(events, keyInput(vk, 0, 0))
		}
		for i := len(events) - 1; i >= 0; i-- {
			events = append(events, keyInput(events[i].X, 0, 2))
		}
	}
	if len(events) == 0 {
		return nil, "ERR_INVALID_PARAMS"
	}
	return events, ""
}

func screenPoint(c winRect, p ports.Point) (int32, int32) {
	// The client rect is already physical under PerMonitorV2. Multiplying
	// normalized coordinates by the physical extent applies DPI exactly once.
	return min(c.r-1, c.l+int32(p.X*float64(c.r-c.l))), min(c.b-1, c.t+int32(p.Y*float64(c.b-c.t)))
}

// Return only releases for the prefix accepted by SendInput. Never release
// an unrelated key when UIPI, a desktop switch or cancellation interrupts.
func releases(sent []winInput) []winInput {
	var pending []winInput
	for _, ev := range sent {
		if ev.Kind == 1 {
			if ev.Y&2 == 0 {
				ev.Y |= 2
				pending = append(pending, ev)
			} else if len(pending) > 0 {
				pending = pending[:len(pending)-1]
			}
		} else {
			switch ev.Flags {
			case 2, 8, 32:
				ev.Flags *= 2
				pending = append(pending, ev)
			case 4, 16, 64:
				if len(pending) > 0 {
					pending = pending[:len(pending)-1]
				}
			}
		}
	}
	for i, j := 0, len(pending)-1; i < j; i, j = i+1, j-1 {
		pending[i], pending[j] = pending[j], pending[i]
	}
	return pending
}

func sendInput(events []winInput) int {
	if len(events) == 0 {
		return 0
	}
	return int(win("SendInput", uintptr(len(events)), uintptr(unsafe.Pointer(&events[0])), unsafe.Sizeof(winInput{})))
}

func interpolate(path []ports.Point, c winRect) []ports.Point {
	if len(path) < 2 {
		return nil
	}
	points := []ports.Point{path[0]}
	for i, p := range path[1:] {
		start := path[i]
		dx, dy := p.X-start.X, p.Y-start.Y
		steps := max(1, int(math.Ceil(math.Hypot(dx*float64(c.r-c.l), dy*float64(c.b-c.t))/8)))
		if len(points)+steps > 512 {
			return nil
		}
		for j := 1; j <= steps; j++ {
			t := float64(j) / float64(steps)
			points = append(points, ports.Point{X: start.X + dx*t, Y: start.Y + dy*t})
		}
	}
	return points
}

func inputHeld() bool {
	for _, key := range []uintptr{1, 2, 4, 16, 17, 18, 91, 92} {
		if win("GetAsyncKeyState", key)&0x8000 != 0 {
			return true
		}
	}
	return false
}

func physicalInput(ctx context.Context, h uintptr, a ports.Action, gate func(bool) ports.GUIError) ports.GUIError {
	if e := gate(false); e != "" {
		return e
	}
	if inputHeld() {
		return "ERR_BUSY"
	}
	a.Report.Method = "send_input"
	switch a.Action {
	case "press_key", "hotkey":
		batch, e := keyboard(a)
		if e != "" {
			return e
		}
		if e = gate(false); e != "" {
			return e
		}
		return sendBatch(sendInput, batch)
	}
	c, ok := clientRect(h)
	if !ok {
		return noWindow
	}
	return runPointer(ctx, windowsPointer(h, gate), c, a)
}

// A partial batch may have delivered a button or modifier down.
// Only release the accepted prefix; do not send the remaining action.
func sendBatch(send func([]winInput) int, batch []winInput) ports.GUIError {
	n := send(batch)
	if n == len(batch) {
		return ""
	}
	if n == 0 {
		return failedInput
	}
	if up := releases(batch[:n]); len(up) > 0 {
		send(up)
	}
	return "ERR_OUTCOME_UNKNOWN"
}

func pointBatch(a ports.Action) []winInput {
	mods := mouseModifiers(a.Modifiers)
	batch := mods
	button := func(flags ...uint32) {
		for _, f := range flags {
			batch = append(batch, winInput{Flags: f})
		}
	}
	switch a.Action {
	case "click":
		button(2, 4)
	case "double_click":
		button(2, 4, 2, 4)
	case "right_click":
		button(8, 16)
	case "middle_click":
		button(32, 64)
	case "scroll":
		batch = append(batch, winInput{Flags: 0x800, Data: uint32(a.Delta)})
	default:
		return nil
	}
	return append(batch, releases(mods)...)
}

func mouseModifiers(names []string) []winInput {
	var mods []winInput
	for _, m := range names {
		mods = append(mods, keyInput(virtualKey(m), 0, 0))
	}
	return mods
}

const (
	foregroundDenied  ports.GUIError = "ERR_FOREGROUND_DENIED"
	foregroundChanged ports.GUIError = "ERR_FOREGROUND_CHANGED"
)

// GetLastInputInfo is session-local. Use modulo DWORD arithmetic at tick wrap.
func foregroundIdle(now, last uint32) bool { return int32(now-last) >= 5000 }

func inputIntegrity(pid int) ports.GUIError {
	own, e := integrity(uint32(os.Getpid()))
	if e != "" {
		return e
	}
	target, e := integrity(uint32(pid))
	if e != "" {
		return e
	}
	if target > own {
		return "ERR_UIPI_BLOCKED"
	}
	return ""
}

type foregroundInput struct {
	now, last uint32
	recent    bool
}

func readForegroundInput() (foregroundInput, ports.GUIError) {
	var last struct{ Size, Tick uint32 }
	last.Size = uint32(unsafe.Sizeof(last))
	if win("GetLastInputInfo", uintptr(unsafe.Pointer(&last))) == 0 {
		return foregroundInput{}, deniedGUI
	}
	now, _, _ := kernel.NewProc("GetTickCount").Call()
	return foregroundInput{now: uint32(now), last: last.Tick, recent: !foregroundIdle(uint32(now), last.Tick)}, ""
}

// Keep a recent input timestamp distinct from held input and other
// conflicts. Only a completed setter can offer a later, read-only check.
func foregroundStatus(before uintptr) (foregroundInput, ports.GUIError) {
	if _, code := activeSession(); code != "" {
		return foregroundInput{}, code
	}
	input, code := readForegroundInput()
	if code != "" {
		return input, code
	}
	if inputHeld() || win("GetAsyncKeyState", 5)&0x8000 != 0 || win("GetAsyncKeyState", 6)&0x8000 != 0 {
		return input, "ERR_BUSY"
	}
	if before == 0 || win("GetForegroundWindow") != before {
		return input, foregroundChanged
	}
	return input, ""
}

func foregroundReady(before uintptr) ports.GUIError {
	input, e := foregroundStatus(before)
	if e != "" {
		return e
	}
	if input.recent {
		return "ERR_BUSY"
	}
	return ""
}

// An unpinned request must have a unique focused element on both reads.
// Count containers too: UIA focus reports do not establish which element
// would receive SendInput. Never switch receivers between reads.
func focusedReceiver(elems []ports.Element, a *ports.Action) ports.GUIError {
	var target *ports.Element
	unknown := false
	for i := range elems {
		unknown = unknown || elems[i].FocusUnknown
		if elems[i].Focused {
			if target != nil {
				a.Report.InputReason = "focus_ambiguous"
				return staleGUI
			}
			target = &elems[i]
		}
	}
	if unknown {
		a.Report.InputReason = "input_check_failed"
		return staleGUI
	}
	if target == nil {
		a.Report.InputReason = "focus_missing"
		return staleGUI
	}
	if a.Target != nil && target.ID != a.Target.ID {
		a.Report.InputReason = "focus_changed"
		return staleGUI
	}
	a.Target = target
	return ""
}

// Explicit refs are already bound by the node. Never fall back to current
// focus when a requested receiver is missing.
func withTextReceiver(a *ports.Action, read func() ([]ports.Element, ports.GUIError), submit func() ports.GUIError) ports.GUIError {
	if a.Ref != "" {
		if a.Target == nil || a.Target.ID != a.Ref {
			a.Report.InputReason = "ref_stale"
			return staleGUI
		}
	} else {
		elems, code := read()
		if code != "" {
			return code
		}
		if code := focusedReceiver(elems, a); code != "" {
			return code
		}
	}
	return submit()
}

func (g *nativeGUI) Act(ctx context.Context, w ports.Window, a ports.Action) error {
	if a.Report == nil {
		a.Report = &ports.ActionReport{Verification: "unverified"}
	}
	if a.Action == "type_text" {
		a.Report.InputReason = "input_check_failed"
	}
	if !g.acting.CompareAndSwap(false, true) {
		return ports.GUIError("ERR_BUSY")
	}
	defer g.acting.Store(false)
	g.pending.Store(nil)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h := handleID(w.ID)
	if a.Action == "activate" {
		if code := g.activate(ctx, w, a.Report, a.ObservationScope); code != "" {
			return code
		}
		return nil
	}
	foreground := a.Ref == "" || a.Action == "focus" || a.Action == "type_text"
	check := func(dragging bool) ports.GUIError {
		if e := g.check(ctx, w.Session); e != "" {
			return e
		}
		if _, e := checkTargetWindow(w, dragging); e != "" {
			return e
		}
		if w.Minimized || win("IsWindowEnabled", h) == 0 {
			a.Report.InputReason = "window_disabled"
			return staleGUI
		}
		if e := inputIntegrity(w.PID); e != "" {
			return e
		}
		if ctx.Err() != nil {
			return "ERR_CANCELLED"
		}
		if foreground && win("GetForegroundWindow") != h {
			return "ERR_WINDOW_NOT_FOCUSED"
		}
		return ""
	}
	gate := func() ports.GUIError { return check(false) }
	if e := gate(); e != "" {
		return e
	}
	before := win("GetForegroundWindow")
	defer func() {
		after := win("GetForegroundWindow")
		if before == h || after == h {
			a.Report.Delivery = "foreground"
		} else if before == after {
			a.Report.Delivery = "background"
		}
	}()
	control := func() ports.GUIError {
		_, code := automationTree(ctx, w, true, &a, gate)
		return code
	}
	var e ports.GUIError
	switch {
	case a.Action == "type_text":
		e = withTextReceiver(&a, func() ([]ports.Element, ports.GUIError) { return g.InputControls(ctx, w) }, control)
	case a.Target != nil:
		e = control()
	default:
		e = physicalInput(ctx, h, a, check)
	}
	if e != "" {
		return e
	}
	return nil
}
