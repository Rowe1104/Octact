package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/ports"
)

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
		{"final refused", "FMF", "final_request", foregroundDenied},
		{"timeout", "FMF", "final_request", notFocused},
		{"denied", "F", "request", foregroundDenied},
		{"pattern refused", "FM", "window_pattern", foregroundDenied},
		{"provider missing", "F", "window_pattern", unavailableGUI},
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
				if tc.name == "cancel during wait" {
					time.AfterFunc(75*time.Millisecond, cancel)
				}
				events := ""
				var report ports.ActionReport
				sample := func() (activationSample, ports.GUIError) {
					elapsed := time.Since(start)
					s := activationSample{front: before, focused: true, maximized: true}
					s.window = ports.Window{ID: "42", PID: 5, Client: ports.Rect{Width: 800, Height: 600}, Scale: 1}
					switch tc.name {
					case "old ID", "locked", "higher integrity", "hung", "modal owner disabled":
						return s, tc.want
					case "minimized", "restore refused", "restore timed out", "restore then request":
						s.window.Minimized = events == "" || tc.name == "restore timed out"
						if !s.window.Minimized && (tc.name == "minimized" || events == "RF") {
							s.front = 42
						}
					case "normal snapped", "same thread focus is insufficient":
						s.maximized = false
					case "async":
						if elapsed >= 100*time.Millisecond {
							s.front = 42
						}
					case "maximized":
						if events == "FM" {
							s.front = 42
						}
					case "final request":
						if events == "FMF" {
							s.front = 42
						}
					case "no child focus":
						if events != "" {
							s.front = 42
							s.focused = false
						}
					case "lost during verify":
						if events != "" && report.ActivationStage != "verify" {
							s.front = 42
						}
					case "manual switch":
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
						return tc.name != "denied" && !(tc.name == "final refused" && events == "FMF")
					},
					reapply: func(check func() ports.GUIError) ports.GUIError {
						if tc.name == "deadline during UIA" {
							time.Sleep(1500 * time.Millisecond)
						}
						if tc.name == "provider missing" {
							return unavailableGUI
						}
						if e := check(); e != "" {
							return e
						}
						events += "M"
						if tc.name == "pattern refused" {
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
				if tc.name == "timeout" && time.Since(start) != 750*time.Millisecond {
					t.Fatal(time.Since(start))
				}
			})
		})
	}
}
