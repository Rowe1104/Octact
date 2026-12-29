package main

import (
	"context"
	"testing"

	"octact/core/ports"
)

func TestWindowsGUIPlatformAdapter(t *testing.T) {
	perMonitor()
	p := platform{}
	desktop := p.Desktop()
	if desktop != "windows" && desktop != "headless" {
		t.Fatalf("unexpected desktop mode: %q", desktop)
	}
	if desktop == "headless" {
		if p.GUI(t.Context()) != nil {
			t.Fatal("headless must return nil GUI")
		}
		return
	}
	g := p.GUI(t.Context())
	if g == nil {
		t.Fatal("expected non-nil GUI on windows desktop")
	}
	sess, gerr := g.Session(t.Context())
	if gerr != "" {
		t.Skipf("interactive desktop session unavailable in this environment: %s", gerr)
	}
	if len(sess.Displays) == 0 {
		t.Fatal("expected at least one display")
	}
	wins, gerr := g.Windows(t.Context(), sess.Generation)
	if gerr != "" {
		t.Fatalf("Windows failed: %s", gerr)
	}
	t.Logf("enumerated %d displays and %d windows", len(sess.Displays), len(wins))
}

func TestGUIPhysicalCoordinatesAndCleanup(t *testing.T) {
	c := winRect{-1920, -300, -320, 900}
	if x, y := screenPoint(c, ports.Point{X: 0.5, Y: 1}); x != -1120 || y != 899 {
		t.Fatal(x, y)
	}
	path := []ports.Point{{}, {X: 0.3, Y: 0.6}, {X: 1, Y: 1}}
	points := interpolate(path, c)
	if len(points) < 100 || points[0] != path[0] || points[len(points)-1] != path[2] {
		t.Fatal(len(points))
	}
	if interpolate(path, winRect{0, 0, 8000, 8000}) != nil {
		t.Fatal("unbounded drag")
	}
	keys, code := keyboard(ports.Action{Action: "hotkey", Modifiers: []string{"Ctrl"}, Key: "e"})
	if code != "" || len(keys) != 4 || keys[0].X != 17 || keys[1].X != 69 {
		t.Fatal(keys)
	}
	if len(releases(keys)) != 0 {
		t.Fatal("extra key up")
	}
	up := releases(append(keys[:1:1], winInput{Flags: 2}, winInput{Flags: 0xe001}))
	if len(up) != 2 || up[0].Flags != 4 || up[1] != keyInput(17, 0, 2) {
		t.Fatal(up)
	}
	text, code := keyboard(ports.Action{Action: "type_text", Text: "中🧭"})
	if code != "" || len(text) != 6 || len(releases(text[:3])) != 1 {
		t.Fatal(text)
	}
}

func TestForegroundIdle(t *testing.T) {
	if foregroundIdle(4999, 0) || !foregroundIdle(5000, 0) || foregroundIdle(1, 2) || !foregroundIdle(3000, ^uint32(1999)) {
		t.Fatal("invalid idle interval")
	}
}
func TestObserveForeground(t *testing.T) {
	for _, tc := range []struct {
		samples []uintptr
		want    ports.GUIError
	}{
		{[]uintptr{1, 1, 2}, ""}, {[]uintptr{1, 3, 2}, foregroundChanged}, {[]uintptr{0, 2}, foregroundChanged}, {[]uintptr{1}, "ERR_WINDOW_NOT_FOCUSED"},
	} {
		i := 0
		code := observeForeground(t.Context(), 1, 2, func() uintptr { v := tc.samples[min(i, len(tc.samples)-1)]; i++; return v })
		if code != tc.want {
			t.Fatal(tc.samples, code)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if code := observeForeground(ctx, 1, 2, func() uintptr { return 2 }); code != "ERR_CANCELLED" {
		t.Fatal(code)
	}
}

func TestRequestForeground(t *testing.T) {
	const lost ports.GUIError = "ERR_WINDOW_NOT_FOCUSED"
	for _, tc := range []struct {
		name           string
		before         uintptr
		granted        bool
		readback, want ports.GUIError
		requests       int
	}{
		{"unknown", 0, true, "", foregroundChanged, 0},
		{"already foreground", 42, false, "", "", 0},
		{"denied", 7, false, "", foregroundDenied, 1},
		{"focus lost", 7, true, lost, lost, 1},
		{"session changed", 7, true, noSession, noSession, 1},
		{"verified", 7, true, "", "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			report := ports.ActionReport{Verification: "unverified"}
			got := requestForeground(42, tc.before, &report, func(h uintptr) ports.GUIError {
				if h != 42 {
					t.Fatal(h)
				}
				calls++
				if !tc.granted {
					return foregroundDenied
				}
				return ""
			}, func() ports.GUIError { return tc.readback })
			if got != tc.want || calls != tc.requests || (report.Verification == "verified") != (got == "") {
				t.Fatal(got, calls, report)
			}
		})
	}
}
