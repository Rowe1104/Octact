package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/ports"
)

const checkRef = "0123456789abcdef0123456789abcdef"

// Replay the b4ecf137 observation points, not an attribution of the stamp.
// The last observed idle at 283.171 ms was 15 ms. Both foreground and
// focus were first observed at 2312.863 ms, and the reply at 2388.515 ms.
func fieldSample(at time.Duration, change bool) activationSample {
	s := activationSample{front: 1, maximized: true, cursorOK: true, window: ports.Window{
		ID: "42", PID: 42, Session: "generation", Scale: 1, Physical: ports.Rect{X: -8, Y: -8, Width: 1936, Height: 1040},
		Client: ports.Rect{Y: 23, Width: 1920, Height: 1009},
	}}
	if at >= 2312863*time.Microsecond {
		s.front = 42
		s.focus = 82
		s.window.Foreground = true
	}
	s.input.now = 162498 + uint32(at.Milliseconds())
	if change && at >= 283171*time.Microsecond {
		s.input.last = 162766
	}
	s.input.recent = !foregroundIdle(s.input.now, s.input.last)
	return s
}

func TestForegroundCheckEligibility(t *testing.T) {
	for _, name := range []string{"field", "unchanged", "busy before", "busy unrelated", "additional input", "cursor moved", "third window", "popup", "menu", "session", "dpi", "permission", "missing focus", "setter failed", "cancelled", "expired", "still background", "late input", "no identity"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var report ports.ActionReport
				var issued activationSample
				var requests, setters, offers int
				io := activationIO{
					request: func() bool { requests++; return false },
					sample: func() (activationSample, ports.GUIError) {
						at := time.Since(start)
						s := fieldSample(at, name != "unchanged" && name != "late input")
						if name == "busy before" {
							s.input.recent = true
						}
						if at >= 500*time.Millisecond {
							switch name {
							case "busy unrelated", "menu":
								return s, "ERR_BUSY"
							case "additional input":
								s.input.last++
							case "cursor moved":
								s.cursor.x++
							case "third window":
								s.front = 9
							case "popup":
								return s, "ERR_WINDOW_DISABLED"
							case "session":
								return s, noSession
							case "dpi":
								s.window.Scale = 1.5
							case "permission":
								return s, deniedGUI
							case "missing focus":
								s.focus = 0
							case "still background":
								s.front = 1
								s.focus = 0
								s.window.Foreground = false
							case "late input":
								if at >= 2388515*time.Microsecond {
									s.input.recent = true
									s.input.last = s.input.now
								}
							}
						}
						return s, ""
					},
					reapply: func(check func() ports.GUIError) ports.GUIError {
						if e := check(); e != "" {
							return e
						}
						setters++
						if name == "cancelled" {
							time.AfterFunc(600*time.Millisecond, cancel)
						}
						if name == "expired" {
							time.Sleep(3500 * time.Millisecond)
						} else {
							time.Sleep(2388515*time.Microsecond - time.Since(start))
						}
						if name == "setter failed" {
							return foregroundDenied
						}
						return ""
					},
					offer: func(s activationSample) string {
						offers++
						if name == "no identity" {
							return ""
						}
						if s.front != 42 || s.focus != 82 || !s.input.recent {
							t.Fatal(s)
						}
						issued = s
						return checkRef
					},
				}
				code := recoverForeground(ctx, 1, 42, io, &report)
				if name == "busy before" {
					if code != "ERR_BUSY" || requests+setters+offers != 0 {
						t.Fatal(code, report)
					}
					return
				}
				if setters != 1 || requests != 1 {
					t.Fatal(requests, setters)
				}
				if name == "unchanged" {
					if code != "" || offers != 0 || report.Activated == nil {
						t.Fatal(code, report)
					}
					return
				}
				if code != "ERR_OUTCOME_UNKNOWN" || report.ActivationStage != "window_pattern" || report.Activated != nil || report.Verification == "verified" ||
					(report.ForegroundCheck == checkRef) != (name == "field") || offers > 1 {
					t.Fatal(code, report, offers)
				}
				if name == "field" && time.Since(start) != 2388515*time.Microsecond {
					t.Fatal("extended activation", time.Since(start))
				}
				if name == "field" {
					// Continue the same clock and same pinned sample in a new read.
					g := &nativeGUI{}
					g.pending.Store(&foregroundCheck{scope: "caller", ref: report.ForegroundCheck, pin: issued, expires: time.Now().Add(foregroundCheckTTL), sample: func(context.Context) (activationSample, ports.GUIError) { return io.sample() }})
					readStart := time.Now()
					w, idle, err := g.WaitForeground(ctx, "caller", report.ForegroundCheck, "42", 42)
					if err != "" || !w.Foreground || idle < 5000 || report.Activated != nil || requests != 1 || setters != 1 {
						t.Fatal("incorrect readback", err, report)
					}
					t.Logf("activation=%s stage=%s read=%s idle_ms=%d F=%d M=%d", code, report.ActivationStage, time.Since(readStart), idle, requests, setters)
				}
			})
		})
	}
}

func TestForegroundCheckReadOnly(t *testing.T) {
	for _, name := range []string{"immediate idle", "remaining idle", "second input", "held", "third window", "focus", "hwnd", "pid", "generation", "monitor", "scale", "popup", "permission", "cursor", "timeout", "cancelled", "expired reference", "wrong scope", "wrong target", "another action", "shutdown"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const reply = 2388515 * time.Microsecond
				pin := fieldSample(reply, true)
				start := time.Now()
				g := &nativeGUI{}
				calls := 0
				p := &foregroundCheck{pin: pin, scope: "caller", ref: checkRef, expires: start.Add(foregroundCheckTTL)}
				p.sample = func(ctx context.Context) (activationSample, ports.GUIError) {
					calls++
					at := reply + time.Since(start)
					if name == "immediate idle" {
						at += 4 * time.Second
					}
					s := fieldSample(at, true)
					if calls >= 2 {
						switch name {
						case "second input":
							s.input.last++
						case "held":
							return s, "ERR_BUSY"
						case "third window":
							s.front = 3
						case "focus":
							s.focus++
						case "hwnd":
							s.window.ID = "43"
						case "pid":
							s.window.PID++
						case "generation":
							s.window.Session = "changed"
						case "monitor":
							s.window.Client.X = 1920
							s.window.Physical.X = 1912
						case "scale":
							s.window.Scale = 1.5
						case "popup":
							return s, "ERR_WINDOW_DISABLED"
						case "permission":
							return s, deniedGUI
						case "cursor":
							s.cursor.y++
						case "another action":
							g.pending.Store(nil)
						case "shutdown":
							return s, noSession
						}
					}
					return s, ""
				}
				g.pending.Store(p)
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				scope, id := "caller", "42"
				switch name {
				case "timeout":
					var stop context.CancelFunc
					ctx, stop = context.WithTimeout(ctx, 100*time.Millisecond)
					defer stop()
				case "cancelled":
					time.AfterFunc(60*time.Millisecond, cancel)
				case "expired reference":
					p.expires = start
				case "wrong scope":
					scope = "other"
				case "wrong target":
					id = "43"
				}
				w, idle, code := g.WaitForeground(ctx, scope, checkRef, id, 42)
				if name == "immediate idle" || name == "remaining idle" {
					if code != "" || idle < 5000 || !w.Foreground || w.Client != pin.window.Client || calls < 2 {
						t.Fatal(w, idle, code)
					}
					if name == "immediate idle" && time.Since(start) != 50*time.Millisecond {
						t.Fatal("unnecessary wait")
					}
					if name == "remaining idle" && (time.Since(start) < 2880*time.Millisecond || time.Since(start) > 3*time.Second) {
						t.Fatal(time.Since(start))
					}
					t.Logf("samples=%d elapsed=%s idle_ms=%d", calls, time.Since(start), idle)
				} else if code == "" || idle != 0 || w.Foreground {
					t.Fatal("unsafe read", code)
				}
				if name == "timeout" && code != "ERR_TIMEOUT" || name == "cancelled" && code != "ERR_CANCELLED" {
					t.Fatal(code)
				}
				if name == "wrong scope" || name == "wrong target" || name == "expired reference" {
					if calls != 0 {
						t.Fatal("inspected unrelated target")
					}
				}
				if _, _, code = g.WaitForeground(ctx, scope, checkRef, id, 42); code != staleGUI {
					t.Fatal("reused reference", code)
				}
			})
		})
	}
}

func TestForegroundCheckSingleConsumer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &nativeGUI{}
		entered, resume := make(chan struct{}), make(chan struct{})
		p := &foregroundCheck{scope: "caller", ref: checkRef, pin: fieldSample(3*time.Second, true), expires: time.Now().Add(foregroundCheckTTL)}
		p.sample = func(context.Context) (activationSample, ports.GUIError) {
			close(entered)
			<-resume
			return fieldSample(6*time.Second, true), ""
		}
		g.pending.Store(p)
		wait := func() ports.GUIError {
			_, _, code := g.WaitForeground(t.Context(), "caller", checkRef, "42", 42)
			return code
		}
		done := make(chan ports.GUIError, 1)
		go func() { done <- wait() }()
		<-entered
		if wait() != staleGUI {
			t.Fatal("concurrent claim")
		}
		g.pending.Store(nil) // another action or a display/session change
		close(resume)
		if <-done != staleGUI || wait() != staleGUI {
			t.Fatal("invalidation ignored")
		}
	})
}
