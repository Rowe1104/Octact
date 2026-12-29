package main

import (
	"context"
	"fmt"
	"os"
	"time"
	"unsafe"

	"octact/core/ports"
)

type cursorPoint struct{ x, y int32 }

func virtualDesktop() winRect {
	metric := func(i uintptr) int32 { return int32(win("GetSystemMetrics", i)) }
	x, y := metric(76), metric(77)
	return winRect{x, y, x + metric(78), y + metric(79)}
}

func (r winRect) contains(p cursorPoint) bool {
	return p.x >= r.l && p.x < r.r && p.y >= r.t && p.y < r.b
}

func absoluteMove(screen winRect, at cursorPoint) (winInput, ports.GUIError) {
	if !screen.contains(at) {
		return winInput{}, staleGUI
	}
	scale := func(v, n int32) uint32 { return uint32((int64(v)*65536 + 32768) / int64(n)) }
	return winInput{X: scale(at.x-screen.l, screen.r-screen.l), Y: scale(at.y-screen.t, screen.b-screen.t), Flags: 0xe001}, ""
}

func pointerHit(h uintptr, p cursorPoint) bool {
	hit := win("WindowFromPoint", uintptr(uint32(p.x))|uintptr(uint32(p.y))<<32)
	return hit != 0 && win("GetAncestor", hit, 2) == h && windowPID(hit) == windowPID(h) && win("IsWindowEnabled", hit) != 0
}

type dragIO struct {
	gate    func() ports.GUIError
	screen  func() winRect
	clip    func() (winRect, bool)
	hit     func(cursorPoint) bool
	cursor  func() (cursorPoint, bool)
	pressed func() bool
	send    func([]winInput) int
}

func windowsDrag(h uintptr, gate func() ports.GUIError) dragIO {
	return dragIO{
		gate: gate, screen: virtualDesktop, send: sendInput,
		clip: func() (winRect, bool) {
			var r winRect
			ok := win("GetClipCursor", uintptr(unsafe.Pointer(&r))) != 0
			return r, ok
		},
		cursor: func() (cursorPoint, bool) {
			var p cursorPoint
			ok := win("GetPhysicalCursorPos", uintptr(unsafe.Pointer(&p))) != 0
			return p, ok
		},
		pressed: func() bool { return win("GetAsyncKeyState", 1)&0x8000 != 0 },
		hit: func(p cursorPoint) bool {
			if !pointerHit(h, p) {
				return false
			}
			// A mouse capture can redirect events even when the hit-test succeeds.
			var state struct {
				size, flags                               uint32
				active, focus, capture, menu, move, caret uintptr
				rect                                      winRect
			}
			state.size = uint32(unsafe.Sizeof(state))
			if win("GetGUIThreadInfo", 0, uintptr(unsafe.Pointer(&state))) == 0 || state.active != h {
				return false
			}
			return state.capture == 0 || win("GetAncestor", state.capture, 2) == h && windowPID(state.capture) == windowPID(h)
		},
	}
}

// A move accepted by SendInput may still be pending or filtered. Only
// observe the original point while waiting. Never inject another move.
func (io dragIO) observe(ctx context.Context, from, to cursorPoint, pressed, changingButton bool) ports.GUIError {
	deadline := time.Now().Add(80 * time.Millisecond)
	for {
		if ctx.Err() != nil {
			return "ERR_CANCELLED"
		}
		actual, ok := io.cursor()
		if !ok {
			return deniedGUI
		}
		button := io.pressed()
		if actual == to && button == pressed {
			return ""
		}
		if actual != from || (!changingButton && button != pressed) || !time.Now().Before(deadline) {
			return "ERR_POINTER_MISMATCH"
		}
		select {
		case <-ctx.Done():
			return "ERR_CANCELLED"
		case <-time.After(time.Millisecond):
		}
	}
}

func (io dragIO) check(screen winRect, at cursorPoint) ports.GUIError {
	if e := io.gate(); e != "" {
		return e
	}
	if io.screen() != screen {
		return noSession
	}
	clip, ok := io.clip()
	if !ok {
		return deniedGUI
	}
	if !clip.contains(at) {
		return "ERR_POINTER_CLIPPED"
	}
	if !io.hit(at) {
		return staleGUI
	}
	return ""
}

func runDrag(ctx context.Context, io dragIO, client winRect, a ports.Action) (result ports.GUIError) {
	points := interpolate(a.Path, client)
	screen := io.screen()
	phase := "preflight"
	confirmed := 0
	clipState := "unknown"
	var held []winInput
	down, up := false, false
	defer func() {
		// Release only the accepted prefix, including on cancellation. A failed
		// press/release observation must not trigger a second press or a replay.
		reason := result
		cleanup := releases(held)
		released := len(cleanup) == 0 || io.send(cleanup) == len(cleanup)
		if !released || (result != "" && len(held) > 0) {
			result = "ERR_OUTCOME_UNKNOWN"
		}
		if os.Getenv("OCTACT_TRACE_POINTER") == "1" {
			if reason == "" {
				reason = "OK"
			}
			fmt.Fprintf(os.Stderr, "octact drag phase=%s reason=%s desktop=%d,%d,%d,%d clip=%s samples=%d confirmed=%d down_sent=%t up_sent=%t cleanup=%d cleanup_ok=%t\n", phase, string(reason), screen.l, screen.t, screen.r-screen.l, screen.b-screen.t, clipState, len(points), confirmed, down, up, len(cleanup), released)
		}
	}()
	if len(points) == 0 {
		return "ERR_LIMIT"
	}
	clip, ok := io.clip()
	if !ok {
		return deniedGUI
	}
	clipState = "full"
	if clip != screen {
		clipState = "restricted"
	}
	path := make([]cursorPoint, len(points))
	for i, p := range points {
		if ctx.Err() != nil {
			return "ERR_CANCELLED"
		}
		x, y := screenPoint(client, p)
		at := cursorPoint{x, y}
		if !screen.contains(at) || !io.hit(at) {
			return staleGUI
		}
		if !clip.contains(at) {
			return "ERR_POINTER_CLIPPED"
		}
		path[i] = at
	}
	mods := mouseModifiers(a.Modifiers)
	press := append(mods, winInput{Flags: 2})
	for i, at := range path {
		if i > 0 {
			// Preserve the existing stroke cadence independently of confirmation.
			select {
			case <-ctx.Done():
				return "ERR_CANCELLED"
			case <-time.After(6 * time.Millisecond):
			}
		}
		phase = "move"
		if e := io.check(screen, at); e != "" {
			return e
		}
		from, ok := io.cursor()
		if !ok {
			return deniedGUI
		}
		if i > 0 && from != path[i-1] || io.pressed() != down {
			return "ERR_POINTER_MISMATCH"
		}
		move, e := absoluteMove(screen, at)
		if e != "" {
			return e
		}
		if ctx.Err() != nil {
			return "ERR_CANCELLED"
		}
		if io.send([]winInput{move}) != 1 {
			return failedInput
		}
		phase = "arrival"
		if e := io.observe(ctx, from, at, down, false); e != "" {
			return e
		}
		// Check again after the move: a hover may change capture or open a popup.
		phase = "hit"
		if e := io.check(screen, at); e != "" {
			return e
		}
		actual, ok := io.cursor()
		if !ok {
			return deniedGUI
		}
		if actual != at || io.pressed() != down {
			return "ERR_POINTER_MISMATCH"
		}
		if ctx.Err() != nil {
			return "ERR_CANCELLED"
		}
		if i == 0 {
			phase = "press"
			n := io.send(press)
			held = press[:n]
			if n != len(press) {
				return failedInput
			}
			down = true
			if e := io.observe(ctx, at, at, true, true); e != "" {
				return e
			}
		}
		confirmed++
	}
	phase = "release"
	release := releases(held)
	n := io.send(release)
	held = append(held, release[:n]...)
	if n != len(release) {
		return failedInput
	}
	up = true
	last := path[len(path)-1]
	if e := io.observe(ctx, last, last, false, true); e != "" {
		return e
	}
	phase = "observed"
	a.Report.PointerPathObserved = true
	return ""
}
