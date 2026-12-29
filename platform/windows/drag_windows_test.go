package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/ports"
)

func TestDragSameWindowDPIChange(t *testing.T) {
	before := ports.Window{ID: "42", PID: 810, Scale: 1.5, Client: ports.Rect{X: 0, Y: 34, Width: 3440, Height: 1334}}
	after := before
	after.Scale = 1
	if sameInputTarget(before, after) {
		t.Fatal("DPI changed")
	}
	after.Client = ports.Rect{X: 0, Y: 23, Width: 1920, Height: 1009}
	if sameInputTarget(before, after) || !sameInputTarget(after, after) {
		t.Fatal("stale geometry or failed rebind")
	}
}

func TestDragGeometry(t *testing.T) {
	// Same window before and after a 144 -> 96 DPI desktop transition.
	// The client is already physical. The second monitor may have a negative origin.
	for _, tc := range []struct {
		client, screen winRect
		want           cursorPoint
	}{
		{winRect{0, 34, 3440, 1368}, winRect{0, 0, 3440, 1440}, cursorPoint{1506, 686}},
		{winRect{0, 23, 1920, 1032}, winRect{-1920, -300, 1920, 1080}, cursorPoint{840, 516}},
		{winRect{1920, 23, 3840, 1032}, winRect{0, 0, 3840, 1080}, cursorPoint{2760, 516}},
	} {
		x, y := screenPoint(tc.client, ports.Point{X: .438, Y: .489})
		if (cursorPoint{x, y}) != tc.want {
			t.Fatal(x, y)
		}
		move, err := absoluteMove(tc.screen, tc.want)
		if err != "" || move.Flags != 0xe001 || decodePoint(tc.screen, move) != tc.want {
			t.Fatal(move, err)
		}
	}
}

func decodePoint(r winRect, move winInput) cursorPoint {
	return cursorPoint{r.l + int32(int64(move.X)*int64(r.r-r.l)/65536), r.t + int32(int64(move.Y)*int64(r.b-r.t)/65536)}
}

func TestDragConfirmation(t *testing.T) {
	const unknown ports.GUIError = "ERR_OUTCOME_UNKNOWN"
	for _, tc := range []struct {
		name              string
		code              ports.GUIError
		moves, downs, ups int
	}{
		{"normal", "", 3, 1, 1},
		{"async", "", 3, 1, 1},
		{"clipped", "ERR_POINTER_CLIPPED", 0, 0, 0},
		{"immobile", "ERR_POINTER_MISMATCH", 1, 0, 0},
		{"wrong-point", "ERR_POINTER_MISMATCH", 1, 0, 0},
		{"read-failed", deniedGUI, 1, 0, 0},
		{"covered-after-move", staleGUI, 1, 0, 0},
		{"restored-before-down", "ERR_POINTER_MISMATCH", 1, 0, 0},
		{"display-changed", noSession, 1, 0, 0},
		{"cancel-before-down", "ERR_CANCELLED", 1, 0, 0},
		{"partial-press", unknown, 1, 0, 0},
		{"button-blocked", unknown, 1, 1, 1},
		{"cancel-during", unknown, 1, 1, 1},
		{"covered-during", unknown, 1, 1, 1},
		{"client-changed", unknown, 1, 1, 1},
		{"clip-changed", unknown, 1, 1, 1},
		{"moved-away", unknown, 1, 1, 1},
		{"stalled-during", unknown, 2, 1, 1},
		{"lost-button", unknown, 2, 1, 1},
		{"stalled-final", unknown, 3, 1, 1},
		{"release-blocked", unknown, 3, 1, 1},
		{"partial-release", unknown, 3, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				report := ports.ActionReport{Verification: "unverified"}
				a := ports.Action{Action: "drag", Modifiers: []string{"Shift"}, Path: []ports.Point{{X: .5, Y: .5}, {X: .6, Y: .5}}, Report: &report}
				client := winRect{0, 23, 160, 183}
				screen := winRect{-1920, -100, 1920, 1080}
				var cursor, prior cursorPoint
				var moves, downs, ups, mods, reads int
				var pressed bool
				io := dragIO{
					gate: func() ports.GUIError {
						if downs > 0 && tc.name == "client-changed" {
							return noWindow
						}
						return ""
					},
					screen: func() winRect {
						if moves > 0 && tc.name == "display-changed" {
							return winRect{0, 0, 3440, 1440}
						}
						return screen
					},
					clip: func() (winRect, bool) {
						if tc.name == "clipped" || tc.name == "clip-changed" && downs > 0 {
							return winRect{0, 0, 86, 200}, true
						}
						return screen, true
					},
					hit: func(cursorPoint) bool {
						return !(moves > 0 && tc.name == "covered-after-move" || downs > 0 && tc.name == "covered-during")
					},
					cursor: func() (cursorPoint, bool) {
						reads++
						if moves > 0 {
							if tc.name == "read-failed" {
								return cursor, false
							}
							if tc.name == "async" && reads == 1 {
								return prior, true
							}
							if tc.name == "restored-before-down" && reads > 1 || tc.name == "moved-away" && downs > 0 && reads > 3 {
								return cursorPoint{}, true
							}
						}
						return cursor, true
					},
					pressed: func() bool { return pressed },
					send: func(events []winInput) int {
						for j, ev := range events {
							if ev.Kind == 1 {
								if tc.name == "partial-release" && ev.Y != 0 && j == 1 {
									return j
								}
								if ev.Y == 0 {
									mods++
								} else {
									mods--
								}
								continue
							}
							switch ev.Flags {
							case 0xe001:
								if len(events) != 1 {
									t.Fatal("movement co-batched with button")
								}
								moves++
								reads = 0
								prior = cursor
								if tc.name != "immobile" && !(tc.name == "stalled-during" && moves == 2 || tc.name == "stalled-final" && moves == 3) {
									cursor = decodePoint(screen, ev)
								}
								if tc.name == "wrong-point" {
									cursor.x++
								}
								if tc.name == "lost-button" && moves == 2 {
									pressed = false
								}
								if tc.name == "cancel-before-down" {
									cancel()
								}
							case 2:
								if reads < 2 || cursor != (cursorPoint{80, 103}) {
									t.Fatal("unconfirmed down")
								}
								if tc.name == "partial-press" {
									return j
								}
								downs++
								pressed = tc.name != "button-blocked"
								if tc.name == "cancel-during" {
									cancel()
								}
							case 4:
								ups++
								pressed = tc.name == "release-blocked"
							default:
								t.Fatalf("unexpected event %+v", ev)
							}
						}
						return len(events)
					},
				}
				start := time.Now()
				result := runDrag(ctx, io, client, a)
				if result != tc.code || moves != tc.moves || downs != tc.downs || ups != tc.ups || mods != 0 || report.PointerPathObserved != (tc.code == "") || report.Verification != "unverified" || time.Since(start) > time.Second {
					t.Fatalf("got %v moves=%d downs=%d ups=%d mods=%d report=%+v", result, moves, downs, ups, mods, report)
				}
			})
		})
	}
}
