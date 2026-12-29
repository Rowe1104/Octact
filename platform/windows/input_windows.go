package main

import (
	"context"
	"math"
	"os"
	"runtime"
	"strings"
	"time"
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
func pointerMove(h uintptr, c winRect, p ports.Point) (winInput, ports.GUIError) {
	x, y := screenPoint(c, p)
	metric := func(i uintptr) int32 { return int32(win("GetSystemMetrics", i)) }
	left, top, width, height := metric(76), metric(77), metric(78), metric(79)
	if width <= 0 || height <= 0 || x < left || y < top || x >= left+width || y >= top+height {
		return winInput{}, staleGUI
	}
	hit := win("WindowFromPoint", uintptr(uint32(x))|uintptr(uint32(y))<<32)
	if win("GetAncestor", hit, 2) != h || windowPID(hit) != windowPID(h) || win("IsWindowEnabled", hit) == 0 {
		return winInput{}, staleGUI
	}
	scale := func(v, n int32) uint32 { return uint32((int64(v)*65536 + 32768) / int64(n)) }
	return winInput{X: scale(x-left, width), Y: scale(y-top, height), Flags: 0xc001 | 0x2000}, ""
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

func physicalInput(ctx context.Context, h uintptr, a ports.Action, gate func() ports.GUIError) (result ports.GUIError) {
	if e := gate(); e != "" {
		return e
	}
	for _, key := range []uintptr{1, 2, 4, 16, 17, 18, 91, 92} {
		if win("GetAsyncKeyState", key)&0x8000 != 0 {
			return "ERR_BUSY"
		}
	}
	var held []winInput
	defer func() {
		// Even after cancellation or a failed gate the pressed keys belong
		// to this action. Release them before returning the uncertain outcome.
		up := releases(held)
		if sendInput(up) != len(up) || len(held) > 0 && result != "" {
			result = "ERR_OUTCOME_UNKNOWN"
		}
	}()
	send := func(batch []winInput) ports.GUIError {
		n := sendInput(batch)
		held = append(held, batch[:n]...)
		if n != len(batch) {
			return failedInput
		}
		return ""
	}
	a.Report.Method = "send_input"
	switch a.Action {
	case "press_key", "hotkey", "type_text":
		batch, e := keyboard(a)
		if e != "" {
			return e
		}
		if e = gate(); e != "" {
			return e
		}
		return send(batch)
	}
	c, ok := clientRect(h)
	if !ok {
		return noWindow
	}
	points := []ports.Point{a.Point}
	if a.Action == "drag" {
		points = interpolate(a.Path, c)
		if len(points) == 0 {
			return "ERR_LIMIT"
		}
	}
	// Preflight the whole path, then hit-test again at each delivery.
	for _, p := range points {
		if _, e := pointerMove(h, c, p); e != "" {
			return e
		}
	}
	var mods []winInput
	for _, m := range a.Modifiers {
		mods = append(mods, keyInput(virtualKey(m), 0, 0))
	}
	for i, p := range points {
		if i > 0 {
			select {
			case <-ctx.Done():
				return "ERR_CANCELLED"
			case <-time.After(6 * time.Millisecond):
			}
		}
		if e := gate(); e != "" {
			return e
		}
		move, e := pointerMove(h, c, p)
		if e != "" {
			return e
		}
		batch := []winInput{move}
		if i == 0 {
			batch = append(batch, mods...)
		}
		button := func(flags ...uint32) {
			for _, f := range flags {
				batch = append(batch, winInput{Flags: f})
			}
		}
		switch a.Action {
		case "drag":
			if i == 0 {
				button(2)
			}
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
			return unavailableGUI
		}
		if i == len(points)-1 {
			if a.Action == "drag" {
				button(4)
			}
			batch = append(batch, releases(mods)...)
		}
		if e := send(batch); e != "" {
			return e
		}
	}
	return ""
}

// requestForeground never retries, injects input or bypasses foreground policy.
// A positive return from SetForegroundWindow alone cannot authorize input.
func requestForeground(h, before uintptr, report *ports.ActionReport, request func(uintptr) bool, verify func() ports.GUIError) ports.GUIError {
	if before == 0 {
		return "ERR_WINDOW_NOT_FOCUSED"
	}
	report.Method = "win32.GetForegroundWindow"
	if before != h {
		report.Method = "win32.SetForegroundWindow"
		if !request(h) {
			return "ERR_WINDOW_NOT_FOCUSED"
		}
	}
	if e := verify(); e != "" {
		return e
	}
	report.Delivery = "foreground"
	report.Verification = "verified"
	return ""
}

func (g *nativeGUI) Act(ctx context.Context, w ports.Window, a ports.Action) error {
	if !g.acting.CompareAndSwap(false, true) {
		return ports.GUIError("ERR_BUSY")
	}
	defer g.acting.Store(false)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h := handleID(w.ID)
	foreground := a.Action != "activate" && (a.Ref == "" || a.Action == "focus" || a.Action == "type_text")
	gate := func() ports.GUIError {
		if e := g.check(ctx, w.Session); e != "" {
			return e
		}
		if _, e := targetWindow(w); e != "" {
			return e
		}
		if w.Minimized || win("IsWindowEnabled", h) == 0 {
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
		if ctx.Err() != nil {
			return "ERR_CANCELLED"
		}
		if foreground && win("GetForegroundWindow") != h {
			return "ERR_WINDOW_NOT_FOCUSED"
		}
		return ""
	}
	if e := gate(); e != "" {
		return e
	}
	if a.Report == nil {
		a.Report = &ports.ActionReport{Verification: "unverified"}
	}
	before := win("GetForegroundWindow")
	if a.Action == "activate" {
		foreground = true // Recheck the session, owner, permission and actual foreground.
		if e := requestForeground(h, before, a.Report, func(target uintptr) bool {
			return win("GetForegroundWindow") == before && win("SetForegroundWindow", target) != 0
		}, gate); e != "" {
			return e
		}
		return nil
	}
	defer func() {
		after := win("GetForegroundWindow")
		if before == h || after == h {
			a.Report.Delivery = "foreground"
		} else if before == after {
			a.Report.Delivery = "background"
		}
	}()
	// Even without a supplied ref, require an editable focused receiver.
	if a.Action == "type_text" && a.Target == nil {
		elems, e := g.Controls(ctx, w)
		if e != "" {
			return e
		}
		for i := range elems {
			if elems[i].Focused {
				if a.Target != nil {
					return staleGUI
				}
				a.Target = &elems[i]
				a.Ref = elems[i].ID
			}
		}
		if a.Target == nil {
			return staleGUI
		}
	}
	if a.Target != nil {
		if _, e := automationTree(ctx, w, &a, gate); e != "" {
			return e
		}
		if a.Action != "type_text" {
			return nil
		}
	}
	if e := physicalInput(ctx, h, a, gate); e != "" {
		return e
	}
	return nil
}
