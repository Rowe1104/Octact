package main

import (
	"context"
	"os"
	"runtime"
	"syscall"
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
	if len(key) == 1 {
		k := key[0]
		if 'a' <= k && k <= 'z' {
			k -= 32
		}
		if 'A' <= k && k <= 'Z' || '0' <= k && k <= '9' {
			return uint32(k)
		}
	}
	return map[string]uint32{"Ctrl": 17, "Shift": 16, "Alt": 18, "Meta": 91, "Enter": 13, "Escape": 27, "ArrowLeft": 37, "ArrowRight": 39, "ArrowUp": 38, "ArrowDown": 40, "Home": 36, "End": 35, "Backspace": 8, "Delete": 46, "Tab": 9, " ": 32, "PageDown": 34, "PageUp": 33}[key]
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
func mouseEvents(h uintptr, a ports.Action) ([]winInput, ports.GUIError) {
	rect, ok := clientRect(h)
	if !ok {
		return nil, noWindow
	}
	metric := func(index uintptr) int32 { return int32(win("GetSystemMetrics", index)) }
	left, top, width, height := metric(76), metric(77), metric(78), metric(79)
	var events []winInput
	move := func(p ports.Point) bool {
		x, y := screenPoint(rect, p)
		if width <= 0 || height <= 0 || x < left || y < top || x >= left+width || y >= top+height {
			return false
		}
		hit := win("WindowFromPoint", uintptr(uint32(x))|uintptr(uint32(y))<<32)
		if win("GetAncestor", hit, 2) != h || windowPID(hit) != windowPID(h) {
			return false
		}
		scale := func(v, n int32) uint32 { return uint32((int64(v)*65536 + 32768) / int64(n)) }
		events = append(events, winInput{X: scale(x-left, width), Y: scale(y-top, height), Flags: 0xc001})
		return true
	}
	button := func(f uint32) { events = append(events, winInput{Flags: f}) }
	if a.Action == "drag" {
		if !move(a.From) {
			return nil, staleGUI
		}
		button(2)
		if !move(a.To) {
			return nil, staleGUI
		}
		button(4)
	} else {
		if !move(a.Point) {
			return nil, staleGUI
		}
		switch a.Action {
		case "click":
			button(2)
			button(4)
		case "double_click":
			button(2)
			button(4)
			button(2)
			button(4)
		case "right_click":
			button(8)
			button(16)
		case "scroll":
			events = append(events, winInput{Flags: 0x800, Data: uint32(a.Delta)})
		default:
			return nil, "ERR_INVALID_PARAMS"
		}
	}
	return events, ""
}
func inputGate(w ports.Window, a ports.Action, blockMS int) ports.GUIError {
	h, e := targetWindow(w)
	if e != "" {
		return e
	}
	if win("GetForegroundWindow") != h || w.Minimized {
		return staleGUI
	}
	own, e := integrity(uint32(os.Getpid()))
	if e != "" {
		return e
	}
	target, e := integrity(uint32(w.PID))
	if e != "" {
		return e
	}
	if target > own {
		return "ERR_UIPI_BLOCKED"
	}
	var last = [2]uint32{8}
	if win("GetLastInputInfo", uintptr(unsafe.Pointer(&last))) == 0 {
		return deniedGUI
	}
	tick, _, _ := kernel.NewProc("GetTickCount64").Call()
	if uint32(tick)-last[1] < uint32(blockMS) {
		return "ERR_BUSY"
	}
	if a.Target != nil {
		child := handleID(a.Target.ID)
		if win("IsChild", h, child) == 0 || windowPID(child) != uint32(w.PID) || win("IsWindowEnabled", child) == 0 || win("IsWindowVisible", child) == 0 {
			return staleGUI
		}
		if a.Action == "type_text" {
			var state struct {
				Size, Flags                               uint32
				Active, Focus, Capture, Menu, Move, Caret uintptr
				Rect                                      winRect
			}
			state.Size = uint32(unsafe.Sizeof(state))
			if win("GetGUIThreadInfo", 0, uintptr(unsafe.Pointer(&state))) == 0 || state.Focus != child || state.Active != h {
				return staleGUI
			}
		}
	}
	return ""
}
func nativeAction(ctx context.Context, w ports.Window, a ports.Action, gate func() error) error {
	h, e := targetWindow(w)
	if e != "" {
		return e
	}
	if a.Target != nil {
		found := false
		nodes, e := controls(ctx, w)
		if e != "" {
			return e
		}
		for _, n := range nodes {
			if n == *a.Target && n.Enabled {
				found = true
				break
			}
		}
		if !found {
			return staleGUI
		}
		if a.Action != "type_text" {
			return semantic(h, a, gate)
		}
	}
	var events []winInput
	switch a.Action {
	case "press_key", "hotkey", "type_text":
		events, e = keyboard(a)
	default:
		events, e = mouseEvents(h, a)
	}
	if e != "" {
		return e
	}
	if err := gate(); err != nil {
		return err
	}
	count := win("SendInput", uintptr(len(events)), uintptr(unsafe.Pointer(&events[0])), unsafe.Sizeof(winInput{}))
	if int(count) != len(events) {
		return failedInput
	}
	return nil
}
func semantic(h uintptr, a ports.Action, gate func() error) error {
	child := handleID(a.Target.ID)
	var msg, param, result uintptr
	var value *uint16
	switch a.Action {
	case "click":
		switch a.Target.Role {
		case "button", "radio", "checkbox":
			msg = 0xf5
		default:
			return ports.GUIError("ERR_UNAVAILABLE")
		}
	case "set_value":
		if a.Target.Role != "input" {
			return ports.GUIError("ERR_UNAVAILABLE")
		}
		var err error
		value, err = syscall.UTF16PtrFromString(a.Text)
		if err != nil {
			return ports.GUIError("ERR_ENCODING")
		}
		msg = 12
	case "focus":
		if err := gate(); err != nil {
			return err
		}
		thread := win("GetWindowThreadProcessId", h, 0)
		current, _, _ := kernel.NewProc("GetCurrentThreadId").Call()
		if thread != current {
			if win("AttachThreadInput", current, thread, 1) == 0 {
				return failedInput
			}
			defer win("AttachThreadInput", current, thread, 0)
		}
		if err := gate(); err != nil {
			return err
		}
		win("SetFocus", child)
		if win("GetFocus") != child {
			return failedInput
		}
		return nil
	case "right_click":
		msg = 0x7b
		param = child
	case "double_click":
		// Standard button controls expose a double click notification only
		// when BS_NOTIFY is set. Never synthesize a coordinate fallback.
		if a.Target.Role != "button" || win("GetWindowLongW", child, ^uintptr(15))&0x4000 == 0 {
			return ports.GUIError("ERR_UNAVAILABLE")
		}
		msg = 0x203
	default:
		return ports.GUIError("ERR_UNAVAILABLE")
	}
	if err := gate(); err != nil {
		return err
	}
	if win("SendMessageTimeoutW", child, msg, param, uintptr(unsafe.Pointer(value)), 0x22, 250, uintptr(unsafe.Pointer(&result))) == 0 || msg == 12 && result == 0 {
		return failedInput
	}
	return nil
}
func (g *nativeGUI) Act(ctx context.Context, w ports.Window, a ports.Action, block int, admit func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	gate := func() error {
		if e := g.check(ctx, w.Session); e != "" {
			return e
		}
		if e := inputGate(w, a, block); e != "" {
			return e
		}
		return admit()
	}
	if err := gate(); err != nil {
		return err
	}
	return nativeAction(ctx, w, a, gate)
}
