package main

import (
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

func TestCapturedBlackFrame(t *testing.T) {
	raw := make([]byte, 8)
	im, code := capturedFrame(raw, 2, 1, true)
	if code != "" || im == nil {
		t.Fatal(code)
	}
	if r, g, b, a := im.At(1, 0).RGBA(); r|g|b != 0 || a != 0xffff {
		t.Fatal(r, g, b, a)
	}
	if failed, code := capturedFrame(raw, 2, 1, false); failed != nil || code != invalidFrame {
		t.Fatal(failed, code)
	}
}
