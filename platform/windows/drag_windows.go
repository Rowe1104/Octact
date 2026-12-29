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

// MOUSEEVENTF_MOVE | MOVE_NOCOALESCE | VIRTUALDESK | ABSOLUTE.
const absoluteMoveFlags = 0x0001 | 0x2000 | 0x4000 | 0x8000

func absoluteMove(screen winRect, at cursorPoint) (winInput, ports.GUIError) {
	if !screen.contains(at) {
		return winInput{}, staleGUI
	}
	// Pixel centers are distinct up to 65536 pixels per axis. On wider
	// virtual desktops reject an unrepresentable pixel before moving.
	scale := func(v, n int64) (uint32, bool) {
		q := (v*65536 + 32768) / n
		return uint32(q), q*n/65536 == v
	}
	x, xok := scale(int64(at.x)-int64(screen.l), int64(screen.r)-int64(screen.l))
	y, yok := scale(int64(at.y)-int64(screen.t), int64(screen.b)-int64(screen.t))
	if !xok || !yok {
		return winInput{}, "ERR_POINTER_MISMATCH"
	}
	return winInput{X: x, Y: y, Flags: absoluteMoveFlags}, ""
}

func pointerHit(h uintptr, p cursorPoint) bool {
	hit := win("WindowFromPoint", uintptr(uint32(p.x))|uintptr(uint32(p.y))<<32)
	return hit != 0 && win("GetAncestor", hit, 2) == h && windowPID(hit) == windowPID(h) && win("IsWindowEnabled", hit) != 0
}

type pointerIO struct {
	gate    func() ports.GUIError
	screen  func() winRect
	clip    func() (winRect, bool)
	hit     func(cursorPoint) bool
	cursor  func() (cursorPoint, bool)
	pressed func() bool
	busy    func() bool
	send    func([]winInput) int
}

func windowsPointer(h uintptr, gate func() ports.GUIError) pointerIO {
	return pointerIO{
		gate: gate, screen: virtualDesktop, send: sendInput, busy: inputHeld,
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

// Keep only classifications. No pointer coordinates, window identity,
// free text or input history may leave this observation.
type pointerObservation struct {
	status, gap, button string
	elapsed             time.Duration
}

func pointerGap(actual, want cursorPoint) string {
	dx, dy := int64(actual.x)-int64(want.x), int64(actual.y)-int64(want.y)
	switch max(dx, -dx, dy, -dy) {
	case 0:
		return "exact"
	case 1:
		return "one"
	case 2, 3, 4:
		return "two_to_four"
	default:
		return "over_four"
	}
}

func (o pointerObservation) String() string {
	if o.status == "" {
		return "observation=none"
	}
	return fmt.Sprintf("observation=%s gap=%s button=%s wait_ms=%d", o.status, o.gap, o.button, o.elapsed.Milliseconds())
}

// A move accepted by SendInput may still be pending or filtered. Only
// observe the original point while waiting. Never inject another move.
func (io pointerIO) observe(ctx context.Context, from, to cursorPoint, pressed, changingButton bool, obs *pointerObservation) ports.GUIError {
	start := time.Now()
	deadline := start.Add(80 * time.Millisecond)
	*obs = pointerObservation{gap: "unknown", button: "unknown"}
	defer func() { obs.elapsed = time.Since(start) }()
	for {
		if ctx.Err() != nil {
			obs.status = "cancelled"
			return "ERR_CANCELLED"
		}
		actual, ok := io.cursor()
		if !ok {
			obs.status = "read_failed"
			return deniedGUI
		}
		button := io.pressed()
		obs.gap = pointerGap(actual, to)
		obs.button = "match"
		if button != pressed {
			obs.button = "mismatch"
		}
		switch {
		case actual == to && button == pressed:
			if !time.Now().Before(deadline) {
				obs.status = "late_sample"
				return "ERR_POINTER_MISMATCH"
			}
			obs.status = "matched"
			return ""
		case actual != from && actual != to:
			obs.status = "off_target"
			return "ERR_POINTER_MISMATCH"
		case !changingButton && button != pressed:
			obs.status = "button_changed"
			return "ERR_POINTER_MISMATCH"
		case !time.Now().Before(deadline):
			if changingButton {
				obs.status = "button_timeout"
			} else {
				obs.status = "stationary_timeout"
			}
			return "ERR_POINTER_MISMATCH"
		}
		select {
		case <-ctx.Done():
			obs.status = "cancelled"
			return "ERR_CANCELLED"
		case <-time.After(time.Millisecond):
		}
	}
}

func (io pointerIO) check(screen winRect, at cursorPoint) ports.GUIError {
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

func runPointer(ctx context.Context, io pointerIO, client winRect, a ports.Action) (result ports.GUIError) {
	var batch []winInput
	points := []ports.Point{a.Point}
	if a.Action == "drag" {
		points = interpolate(a.Path, client)
	} else {
		batch = pointBatch(a)
		if len(batch) == 0 {
			return unavailableGUI
		}
	}
	screen := io.screen()
	phase := "preflight"
	var obs pointerObservation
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
		if reason == "ERR_POINTER_MISMATCH" {
			a.Report.PointerReason = obs.status
		}
		if a.Action == "drag" && os.Getenv("OCTACT_TRACE_POINTER") == "1" {
			if reason == "" {
				reason = "OK"
			}
			fmt.Fprintf(os.Stderr, "octact drag phase=%s reason=%s geometry_changed=%t clip=%s samples=%d confirmed=%d down_sent=%t up_sent=%t cleanup=%d cleanup_ok=%t %s\n",
				phase, reason, io.screen() != screen, clipState, len(points), confirmed, down, up, len(cleanup), released, obs.String())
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
	moves := make([]winInput, len(points))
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
		move, e := absoluteMove(screen, at)
		if e != "" {
			obs = pointerObservation{status: "unrepresentable", gap: "unknown", button: "unknown"}
			return e
		}
		moves[i] = move
		path[i] = at
	}
	var press []winInput
	if a.Action == "drag" {
		press = append(mouseModifiers(a.Modifiers), winInput{Flags: 2})
	}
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
		obs = pointerObservation{}
		if e := io.check(screen, at); e != "" {
			return e
		}
		from, ok := io.cursor()
		if !ok {
			return deniedGUI
		}
		if io.pressed() != down {
			obs.status = "button_changed"
			obs.button = "mismatch"
			obs.gap = "unknown"
			return "ERR_POINTER_MISMATCH"
		}
		if i > 0 && from != path[i-1] {
			obs.status = "position_changed"
			obs.gap = pointerGap(from, path[i-1])
			obs.button = "match"
			return "ERR_POINTER_MISMATCH"
		}
		if i == 0 && io.busy() {
			return "ERR_BUSY"
		}
		if ctx.Err() != nil {
			return "ERR_CANCELLED"
		}
		if io.send(moves[i:i+1]) != 1 {
			return failedInput
		}
		phase = "arrival"
		if e := io.observe(ctx, from, at, down, false, &obs); e != "" {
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
		if io.pressed() != down {
			obs.status = "button_changed"
			obs.button = "mismatch"
			return "ERR_POINTER_MISMATCH"
		}
		if actual != at {
			obs.status = "position_changed"
			obs.gap = pointerGap(actual, at)
			return "ERR_POINTER_MISMATCH"
		}
		if i == 0 && io.busy() {
			return "ERR_BUSY"
		}
		if ctx.Err() != nil {
			return "ERR_CANCELLED"
		}
		if batch != nil {
			// The movement-only phase cannot inject buttons or modifiers.
			return sendBatch(io.send, batch)
		}
		if i == 0 {
			phase = "press"
			n := io.send(press)
			held = press[:n]
			if n != len(press) {
				return failedInput
			}
			down = true
			if e := io.observe(ctx, at, at, true, true, &obs); e != "" {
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
	if e := io.observe(ctx, last, last, false, true, &obs); e != "" {
		return e
	}
	phase = "observed"
	a.Report.PointerPathObserved = true
	return ""
}
