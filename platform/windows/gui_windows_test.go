package main

import (
	"testing"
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
