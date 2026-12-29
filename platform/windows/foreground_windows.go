package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"octact/core/ports"
)

// Only the timestamp gate may be outstanding. The stamp has no source
// attribution. Do not accept movement, a second change, or a change first
// observed after the setter or after the target took the foreground.
type idleObservation struct {
	watching, pending bool
	start             activationSample
	last              uint32
	focus             uintptr
}

func (o *idleObservation) arm(s activationSample) {
	o.watching = true
	o.start = s
}

func (o *idleObservation) observe(s activationSample, before, target uintptr) ports.GUIError {
	if !s.input.recent && !o.pending {
		return ""
	}
	if !s.cursorOK || !o.start.cursorOK || s.cursor != o.start.cursor || int32(s.input.now-s.input.last) < 0 {
		return "ERR_BUSY"
	}
	if !o.pending {
		if !o.watching || s.front != before || s.input.last == o.start.input.last || int32(s.input.last-o.start.input.now) < 0 {
			return "ERR_BUSY"
		}
		o.pending = true
		o.last = s.input.last
	}
	if s.input.last != o.last || !s.input.recent {
		return "ERR_BUSY"
	}
	if s.front == target {
		if s.focus == 0 || o.focus != 0 && s.focus != o.focus {
			return notFocused
		}
		o.focus = s.focus
	}
	return ""
}

type windowIdentity struct {
	thread, class, owner      uintptr
	processStart, threadStart syscall.Filetime
}

// A PID or HWND alone does not identify an incarnation. Failure to establish
// identity disables the optional observation, not the original action.
func identifyWindow(h uintptr, pid int, thread uintptr) windowIdentity {
	if thread == 0 || win("GetWindowThreadProcessId", h, 0) != thread || windowPID(h) != uint32(pid) {
		return windowIdentity{}
	}
	p, err := syscall.OpenProcess(0x1000, false, uint32(pid))
	if err != nil {
		return windowIdentity{}
	}
	defer syscall.CloseHandle(p)
	t, _, _ := kernel.NewProc("OpenThread").Call(0x0800, 0, thread)
	if t == 0 {
		return windowIdentity{}
	}
	defer syscall.CloseHandle(syscall.Handle(t))
	id := windowIdentity{thread: thread, class: win("GetClassLongPtrW", h, ^uintptr(31)), owner: win("GetWindow", h, 4)} // GCW_ATOM, GW_OWNER
	var exit, kernelTime, userTime syscall.Filetime
	process, _, _ := kernel.NewProc("GetProcessIdOfThread").Call(t)
	if id.class == 0 || process != uintptr(pid) || syscall.GetProcessTimes(p, &id.processStart, &exit, &kernelTime, &userTime) != nil {
		return windowIdentity{}
	}
	ok, _, _ := kernel.NewProc("GetThreadTimes").Call(t, uintptr(unsafe.Pointer(&id.threadStart)), uintptr(unsafe.Pointer(&exit)), uintptr(unsafe.Pointer(&kernelTime)), uintptr(unsafe.Pointer(&userTime)))
	if ok == 0 || id.threadStart == (syscall.Filetime{}) || id.processStart == (syscall.Filetime{}) {
		return windowIdentity{}
	}
	return id
}

const foregroundCheckTTL = 15 * time.Second

type foregroundCheck struct {
	scope, ref string
	expires    time.Time
	claimed    atomic.Bool
	pin        activationSample
	identity   windowIdentity
	sample     func(context.Context) (activationSample, ports.GUIError)
}

func (p *foregroundCheck) stillCurrent() bool {
	h := p.pin.front
	input, code := readForegroundInput()
	var cursor cursorPoint
	if code != "" || input.last != p.pin.input.last || win("GetPhysicalCursorPos", uintptr(unsafe.Pointer(&cursor))) == 0 || cursor != p.pin.cursor {
		return false
	}
	state, ok := foregroundThread()
	r, frameOK := windowRect(h)
	c, clientOK := clientRect(h)
	return ok && win("GetForegroundWindow") == h && state.active == h && state.focus == p.pin.focus &&
		win("GetAncestor", state.focus, 2) == h && windowPID(state.focus) == uint32(p.pin.window.PID) &&
		state.capture == 0 && state.menu == 0 && state.move == 0 && state.flags&0x1e == 0 &&
		frameOK && clientOK && r.rect(1) == p.pin.window.Physical && c.rect(1) == p.pin.window.Client &&
		float64(win("GetDpiForWindow", h))/96 == p.pin.window.Scale &&
		win("GetWindowThreadProcessId", h, 0) == p.identity.thread && windowPID(h) == uint32(p.pin.window.PID) &&
		win("GetWindow", h, 4) == p.identity.owner && win("IsWindowVisible", h) != 0 && win("IsZoomed", h) != 0 && !activationBlocked(h)
}

func (g *nativeGUI) offerForeground(scope string, s activationSample, id windowIdentity, sample func(context.Context) (activationSample, ports.GUIError)) string {
	if scope == "" || id.thread == 0 || identifyWindow(s.front, s.window.PID, id.thread) != id {
		return ""
	}
	var key [16]byte
	rand.Read(key[:])
	p := &foregroundCheck{scope: scope, ref: hex.EncodeToString(key[:]), pin: s, identity: id, expires: time.Now().Add(foregroundCheckTTL)}
	if !p.stillCurrent() {
		return ""
	}
	p.sample = func(ctx context.Context) (activationSample, ports.GUIError) {
		if !p.stillCurrent() || identifyWindow(s.front, s.window.PID, id.thread) != id {
			return activationSample{}, staleGUI
		}
		current, code := sample(ctx)
		if code != "" {
			return current, code
		}
		if !p.stillCurrent() || identifyWindow(s.front, s.window.PID, id.thread) != id {
			return activationSample{}, staleGUI
		}
		return current, ""
	}
	g.pending.Store(p)
	return p.ref
}

func checkDeadline(ctx context.Context) ports.GUIError {
	if ctx.Err() == context.Canceled {
		return "ERR_CANCELLED"
	}
	if until, ok := ctx.Deadline(); ctx.Err() != nil || ok && !time.Now().Before(until) {
		return "ERR_TIMEOUT"
	}
	return ""
}

func (g *nativeGUI) WaitForeground(ctx context.Context, scope, ref, window string, pid int) (ports.Window, uint32, ports.GUIError) {
	p := g.pending.Load()
	if p == nil || scope == "" || p.scope != scope || ref != p.ref || !p.claimed.CompareAndSwap(false, true) {
		return ports.Window{}, 0, staleGUI
	}
	if window != p.pin.window.ID || pid != p.pin.window.PID {
		g.pending.CompareAndSwap(p, nil)
		return ports.Window{}, 0, noWindow
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, idle, code := waitForIdle(ctx, p.pin, func() (activationSample, ports.GUIError) {
		if g.pending.Load() != p || g.acting.Load() || !time.Now().Before(p.expires) {
			return activationSample{}, staleGUI
		}
		s, code := p.sample(ctx)
		if code != "" {
			return s, code
		}
		if g.pending.Load() != p || g.acting.Load() || !time.Now().Before(p.expires) {
			return s, staleGUI
		}
		return s, ""
	})
	if !g.pending.CompareAndSwap(p, nil) && code == "" {
		return ports.Window{}, 0, staleGUI
	}
	return w, idle, code
}

func waitForIdle(ctx context.Context, pin activationSample, sample func() (activationSample, ports.GUIError)) (ports.Window, uint32, ports.GUIError) {
	ready := false
	for {
		if e := checkDeadline(ctx); e != "" {
			return ports.Window{}, 0, e
		}
		s, code := sample()
		if e := checkDeadline(ctx); e != "" {
			return ports.Window{}, 0, e
		}
		if code != "" {
			return ports.Window{}, 0, code
		}
		if s.front != pin.front || !s.window.Foreground || s.focus == 0 || s.focus != pin.focus {
			return ports.Window{}, 0, foregroundChanged
		}
		if !s.maximized || s.window.Minimized || s.window.Session != pin.window.Session || !sameInputTarget(pin.window, s.window) ||
			s.window.Client.Width <= 0 || s.window.Client.Height <= 0 || s.window.Elevated != pin.window.Elevated {
			return ports.Window{}, 0, staleGUI
		}
		if !s.cursorOK || s.cursor != pin.cursor || s.input.last != pin.input.last || int32(s.input.now-s.input.last) < 0 {
			return ports.Window{}, 0, "ERR_BUSY"
		}
		if foregroundIdle(s.input.now, s.input.last) {
			if ready {
				return s.window, s.input.now - s.input.last, ""
			}
			ready = true
		} else if ready {
			return ports.Window{}, 0, "ERR_BUSY"
		}
		select {
		case <-ctx.Done():
			return ports.Window{}, 0, checkDeadline(ctx)
		case <-time.After(50 * time.Millisecond):
		}
	}
}
