package main

import (
	"context"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/ports"
)

func TestAutoFocusReadback(t *testing.T) {
	for _, tc := range []struct {
		want, mismatch, putFails, getFails bool
	}{
		{}, {want: true}, {mismatch: true}, {want: true, mismatch: true},
		{want: true, putFails: true}, {want: true, getFails: true}, {getFails: true},
	} {
		const fail = 0x80004005
		o := &automation{table: new([84]uintptr)}
		var put, get int
		o.table[59] = syscall.NewCallback(func(_ *automation, mode uintptr) uintptr {
			put++
			if tc.putFails || (mode != 0) != tc.want {
				return fail
			}
			return 0
		})
		o.table[58] = syscall.NewCallback(func(_ *automation, state *int32) uintptr {
			get++
			if tc.getFails {
				return fail
			}
			if tc.want != tc.mismatch {
				*state = 1
			} else {
				*state = 0
			}
			return 0
		})
		ok := o.setAutoFocus(tc.want)
		if ok != (!tc.mismatch && !tc.putFails && !tc.getFails) || put != 1 || get > 1 || (get == 0) != tc.putFails {
			t.Fatalf("%+v: ok=%v put=%d get=%d", tc, ok, put, get)
		}
	}
}

func TestReapplyWindowPatternInterface(t *testing.T) {
	root := &automation{table: new([84]uintptr)}
	pattern := &automation{table: new([84]uintptr)}
	const noInterface = 0x80004002
	var events string
	var missing bool
	root.table[16] = syscall.NewCallback(func(_ *automation, _ uintptr, _ **automation) uintptr {
		events += "untyped"
		return noInterface
	})
	root.table[14] = syscall.NewCallback(func(_ *automation, id uintptr, iid *syscall.GUID, out **automation) uintptr {
		events += "Q"
		want := syscall.GUID{Data1: 0x0faef453, Data2: 0x9208, Data3: 0x43ef, Data4: [8]byte{0xbb, 0xb2, 0x3b, 0x48, 0x51, 0x77, 0x86, 0x4f}}
		if id != 10009 || iid == nil || *iid != want || missing {
			return noInterface
		}
		*out = pattern
		return 0
	})
	pattern.table[11] = syscall.NewCallback(func(_ *automation, state *int32) uintptr { events += "I"; *state = 2; return 0 })
	pattern.table[10] = syscall.NewCallback(func(_ *automation, state *int32) uintptr { events += "V"; *state = 1; return 0 })
	pattern.table[5] = syscall.NewCallback(func(_ *automation, state uintptr) uintptr {
		events += "M"
		if state != 1 {
			return 0x80070057
		}
		return 0
	})
	pattern.table[2] = syscall.NewCallback(func(_ *automation) uintptr { events += "R"; return 0 })
	for _, tc := range []struct {
		missing    bool
		gate, want ports.GUIError
		order      string
	}{
		{false, "", "", "QIVCMR"},
		{false, "ERR_BUSY", "ERR_BUSY", "QIVCR"},
		{true, "", unavailableGUI, "Q"},
	} {
		events, missing = "", tc.missing
		got := reapplyWindowPattern(root, func() ports.GUIError { events += "C"; return tc.gate })
		if got != tc.want || events != tc.order {
			t.Fatalf("missing=%t gate=%q: got %q, calls %q", missing, tc.gate, got, events)
		}
	}
}

// Fake time drives the same bounded recovery as Win32. Each letter is a
// dispatch, never a sample: R restore, F foreground, M reapply maximized.
func TestForegroundRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, events, stage string
		want                ports.GUIError
	}{
		{"current", "", "verify", ""},
		{"unknown", "", "target", foregroundChanged},
		{"locked", "", "target", locked},
		{"old ID", "", "target", noWindow},
		{"higher integrity", "", "target", "ERR_UIPI_BLOCKED"},
		{"modal owner disabled", "", "target", "ERR_WINDOW_DISABLED"},
		{"hung", "", "target", "ERR_BUSY"},
		{"minimized", "R", "verify", ""},
		{"restore then request", "RF", "verify", ""},
		{"restore refused", "R", "restore", foregroundDenied},
		{"restore timed out", "R", "restore", notFocused},
		{"async", "F", "verify", ""},
		{"normal snapped", "F", "request", notFocused},
		{"maximized", "FM", "verify", ""},
		{"final request", "FMF", "verify", ""},
		{"final zero unchanged", "FMF", "final_request", notFocused},
		{"final zero delayed", "FMF", "verify", ""},
		{"both zero delayed", "FMF", "verify", ""},
		{"timeout", "FMF", "final_request", notFocused},
		{"zero ordinary unchanged", "F", "request", notFocused},
		{"zero delayed", "F", "verify", ""},
		{"zero maximized provider", "FM", "verify", ""},
		{"zero provider rejected", "FM", "window_pattern", "ERR_OUTCOME_UNKNOWN"},
		{"zero focus missing", "F", "verify", notFocused},
		{"zero focus changing", "F", "verify", notFocused},
		{"zero switched", "F", "request", foregroundChanged},
		{"zero busy", "F", "request", "ERR_BUSY"},
		{"zero permission denied", "F", "request", deniedGUI},
		{"zero popup", "F", "request", "ERR_WINDOW_DISABLED"},
		{"zero transient resize", "F", "request", staleGUI},
		{"zero DPI before UIA", "F", "window_pattern", staleGUI},
		{"zero DPI after UIA", "FM", "window_pattern", "ERR_OUTCOME_UNKNOWN"},
		{"zero verify moved", "F", "verify", staleGUI},
		{"zero provider delayed switch", "F", "verify", ""},
		{"zero cancelled", "F", "request", "ERR_CANCELLED"},
		{"zero short deadline", "F", "request", "ERR_TIMEOUT"},
		{"pattern refused", "FM", "window_pattern", "ERR_OUTCOME_UNKNOWN"},
		{"provider missing", "F", "window_pattern", unavailableGUI},
		{"provider skipped check", "F", "window_pattern", unavailableGUI},
		{"layout changed", "F", "window_pattern", staleGUI},
		{"manual switch", "F", "request", foregroundChanged},
		{"input", "F", "request", "ERR_BUSY"},
		{"session changed", "F", "request", noSession},
		{"same thread focus is insufficient", "F", "request", notFocused},
		{"no child focus", "F", "verify", notFocused},
		{"lost during verify", "F", "verify", foregroundChanged},
		{"cancelled", "", "target", "ERR_CANCELLED"},
		{"cancel during wait", "F", "request", "ERR_CANCELLED"},
		{"deadline during UIA", "F", "window_pattern", "ERR_TIMEOUT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				before := uintptr(1)
				if tc.name == "current" {
					before = 42
				}
				if tc.name == "unknown" {
					before = 0
				}
				if tc.name == "cancelled" {
					cancel()
				}
				if tc.name == "zero short deadline" {
					var stop context.CancelFunc
					ctx, stop = context.WithTimeout(ctx, 85*time.Millisecond)
					defer stop()
				}
				if tc.name == "cancel during wait" || tc.name == "zero cancelled" {
					time.AfterFunc(75*time.Millisecond, cancel)
				}
				events := ""
				var report ports.ActionReport
				sample := func() (activationSample, ports.GUIError) {
					elapsed := time.Since(start)
					s := activationSample{front: before, focus: 81, maximized: true}
					s.window = ports.Window{ID: "42", PID: 5, Client: ports.Rect{Width: 800, Height: 600}, Scale: 1}
					// Keep the maximized layout pinned across the setter. A plain
					// Win32 foreground transition can still refresh the layout.
					if s.front == 42 || strings.Contains(tc.events, "M") {
						s.window.Scale = 1.5
						s.window.Client.Width = 1200
					}
					switch tc.name {
					case "old ID", "locked", "higher integrity", "hung", "modal owner disabled":
						return s, tc.want
					case "minimized", "restore refused", "restore timed out", "restore then request":
						s.window.Minimized = events == "" || tc.name == "restore timed out"
						if !s.window.Minimized && (tc.name == "minimized" || events == "RF") {
							s.front = 42
						}
					case "normal snapped", "same thread focus is insufficient", "zero ordinary unchanged":
						s.maximized = false
					case "async", "zero delayed":
						if elapsed >= 100*time.Millisecond {
							s.front = 42
						}
					case "maximized", "zero maximized provider":
						if events == "FM" {
							s.front = 42
						}
					case "final zero delayed", "both zero delayed":
						if events == "FMF" && elapsed >= 600*time.Millisecond {
							s.front = 42
						}
					case "zero busy", "zero permission denied", "zero popup":
						if elapsed >= 50*time.Millisecond {
							return s, tc.want
						}
					case "zero transient resize":
						if elapsed == 50*time.Millisecond {
							s.window.Client.X++
						}
					case "zero DPI before UIA":
						if report.ActivationStage == "window_pattern" {
							s.window.Scale = 2
						}
					case "zero DPI after UIA":
						if events == "FM" {
							s.window.Scale = 2
						}
					case "zero provider delayed switch":
						if report.ActivationStage == "window_pattern" || report.ActivationStage == "verify" {
							s.front = 42
						}
					case "zero focus changing", "zero verify moved":
						if events != "" {
							s.front = 42
						}
						if report.ActivationStage == "verify" {
							if tc.name == "zero focus changing" {
								s.focus++
							} else {
								s.window.Client.X++
							}
						}
					case "final request":
						if events == "FMF" {
							s.front = 42
						}
					case "no child focus", "zero focus missing":
						if events != "" {
							s.front = 42
							s.focus = 0
						}
					case "lost during verify":
						if events != "" && report.ActivationStage != "verify" {
							s.front = 42
						}
					case "manual switch", "zero switched":
						if events != "" {
							s.front = 9
						}
					case "session changed", "input":
						if elapsed >= 50*time.Millisecond {
							return s, tc.want
						}
					case "layout changed":
						s.maximized = report.ActivationStage != "window_pattern"
					}
					if s.front == 42 {
						s.window.Foreground = true
						s.window.Scale = 1.5
						s.window.Client.Width = 1200
					}
					return s, ""
				}
				io := activationIO{sample: sample,
					restore: func() bool { events += "R"; return tc.name != "restore refused" },
					request: func() bool {
						events += "F"
						return !(strings.HasPrefix(tc.name, "zero ") || tc.name == "both zero delayed" || strings.HasPrefix(tc.name, "final zero ") && events == "FMF")
					},
					reapply: func(check func() ports.GUIError) ports.GUIError {
						if tc.name == "deadline during UIA" {
							time.Sleep(1500 * time.Millisecond)
						}
						if tc.name == "provider missing" {
							return unavailableGUI
						}
						if tc.name == "provider skipped check" {
							return ""
						}
						if e := check(); e != "" {
							return e
						}
						events += "M"
						if tc.name == "pattern refused" || tc.name == "zero provider rejected" {
							return foregroundDenied
						}
						return ""
					}}
				got := recoverForeground(ctx, before, 42, io, &report)
				if got != tc.want || events != tc.events || report.ActivationStage != tc.stage || (report.Verification == "verified") != (got == "") {
					t.Fatal(got, events, report)
				}
				if got == "" && (report.Activated == nil || !report.Activated.Foreground || report.Activated.Scale != 1.5 || report.Activated.Client.Width != 1200 || report.Delivery != "foreground") {
					t.Fatal(report)
				}
				if got != "" && report.Activated != nil {
					t.Fatal(report)
				}
				if want, ok := map[string]time.Duration{
					"zero ordinary unchanged": 250, "zero delayed": 100, "final zero delayed": 600,
					"both zero delayed": 600, "final zero unchanged": 750, "zero maximized provider": 250,
					"zero cancelled": 75, "zero short deadline": 85, "timeout": 750,
				}[tc.name]; ok && time.Since(start) != want*time.Millisecond {
					t.Fatal(time.Since(start))
				}
			})
		})
	}
}

func TestActivationDispatchBoundary(t *testing.T) {
	const unknown ports.GUIError = "ERR_OUTCOME_UNKNOWN"
	for _, tc := range []struct {
		name      string
		want      ports.GUIError
		submitted bool
	}{
		{"delayed focus", "", true},
		{"short caller", "ERR_TIMEOUT", false},
		{"late preparation", "ERR_TIMEOUT", false},
		{"cancel before", "ERR_CANCELLED", false},
		{"cancel during", unknown, true},
		{"cancel on return", unknown, true},
		{"cancel while observing", unknown, true},
		{"cancel on verify", unknown, true},
		{"late success", unknown, true},
		{"shorter caller elapsed", unknown, true},
		{"third window", unknown, true},
		{"transient third window", unknown, true},
		{"transient popup", unknown, true},
		{"transient focus loss", unknown, true},
		{"user input", unknown, true},
		{"popup", unknown, true},
		{"session", unknown, true},
		{"permission", unknown, true},
		{"monitor changed", unknown, true},
		{"focus changed", unknown, true},
		{"no focus", unknown, true},
		{"restored to maximized", notFocused, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.name == "short caller" || tc.name == "shorter caller elapsed" {
					budget := 2800 * time.Millisecond
					if tc.submitted {
						budget = 3 * time.Second
					}
					var stop context.CancelFunc
					ctx, stop = context.WithTimeout(ctx, budget)
					defer stop()
				}
				var report ports.ActionReport
				var restored bool
				var sent atomic.Bool
				var requests, setters int
				start := time.Now()
				io := activationIO{
					restore: func() bool { restored = true; return true },
					request: func() bool { requests++; return false },
					sample: func() (activationSample, ports.GUIError) {
						s := activationSample{front: 1, maximized: true, window: ports.Window{
							ID: "42", PID: 5, Scale: 1.5, Physical: ports.Rect{X: -1928, Y: -8, Width: 1936, Height: 1048},
							Client: ports.Rect{X: -1920, Y: 23, Width: 1920, Height: 1009},
						}}
						s.window.Minimized = tc.name == "restored to maximized" && !restored
						if !sent.Load() {
							return s, ""
						}
						s.front, s.focus, s.window.Foreground = 42, 81, true
						switch tc.name {
						case "third window":
							s.front = 9
						case "transient third window", "transient popup", "transient focus loss":
							elapsed := time.Since(start)
							if elapsed >= 500*time.Millisecond && elapsed < 700*time.Millisecond {
								switch tc.name {
								case "transient popup":
									return s, "ERR_WINDOW_DISABLED"
								case "transient third window":
									s.front = 9
								default:
									s.front = 1
								}
							}
						case "user input":
							return s, "ERR_BUSY"
						case "popup":
							return s, "ERR_WINDOW_DISABLED"
						case "session":
							return s, noSession
						case "permission":
							return s, "ERR_UIPI_BLOCKED"
						case "monitor changed":
							s.window.Client.X = 0
							s.window.Physical.X = -8
							s.window.Scale = 1
						case "cancel while observing":
							s.front = 1
						case "no focus":
							s.focus = 0
						case "focus changed":
							if report.ActivationStage == "verify" {
								s.focus++
							}
						case "cancel on verify":
							if report.ActivationStage == "verify" {
								cancel()
							}
						}
						return s, ""
					},
					reapply: func(check func() ports.GUIError) ports.GUIError {
						switch tc.name {
						case "late preparation":
							time.Sleep(700 * time.Millisecond)
						case "cancel before":
							cancel()
						}
						if e := check(); e != "" {
							return e
						}
						sent.Store(true)
						setters++
						delay := 2013 * time.Millisecond
						switch tc.name {
						case "cancel during":
							time.AfterFunc(100*time.Millisecond, cancel)
						case "late success":
							delay = 3300 * time.Millisecond
						case "shorter caller elapsed":
							delay = 2800 * time.Millisecond
						}
						time.Sleep(delay)
						switch tc.name {
						case "cancel on return":
							cancel()
						case "cancel while observing":
							time.AfterFunc(20*time.Millisecond, cancel)
						}
						return ""
					},
				}
				got := recoverForeground(ctx, 1, 42, io, &report)
				if got != tc.want || requests != 1 || setters > 1 || sent.Load() != tc.submitted || (report.Activated != nil) != (got == "") || (report.Verification == "verified") != (got == "") {
					t.Fatalf("got %q requests=%d setters=%d report=%+v", got, requests, setters, report)
				}
				if got == unknown && (report.Delivery != "unknown" || report.Verification != "unverified") {
					t.Fatal(report)
				}
				if (tc.name == "delayed focus" || tc.name == "cancel during") && time.Since(start) != 2263*time.Millisecond {
					t.Fatal(time.Since(start))
				}
			})
		})
	}
}
