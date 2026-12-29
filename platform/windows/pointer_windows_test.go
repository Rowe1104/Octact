package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/ports"
)

func TestPointActionGate(t *testing.T) {
	for _, action := range []string{"click", "right_click", "middle_click", "double_click", "scroll"} {
		for _, tc := range []struct {
			name   string
			code   ports.GUIError
			reason string
			count  int
		}{
			{"immediate", "", "", 1},
			{"queued", "", "", 1},
			{"clip", "ERR_POINTER_CLIPPED", "", 0},
			{"stuck", "ERR_POINTER_MISMATCH", "stationary_timeout", 0},
			{"one_pixel_off", "ERR_POINTER_MISMATCH", "off_target", 0},
			{"delayed_beyond_timeout", "ERR_POINTER_MISMATCH", "stationary_timeout", 0},
			{"late_matching_read", "ERR_POINTER_MISMATCH", "late_sample", 0},
			{"cancelled", "ERR_CANCELLED", "", 0},
			{"covered", staleGUI, "", 0},
			{"capture_or_focus_changed", "ERR_WINDOW_NOT_FOCUSED", "", 0},
			{"button_changed", "ERR_POINTER_MISMATCH", "button_changed", 0},
			{"modifier_changed", "ERR_BUSY", "", 0},
			{"reverted", "ERR_POINTER_MISMATCH", "position_changed", 0},
		} {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					screen := winRect{-1920, -300, 1920, 1080}
					client := winRect{0, 23, 1920, 1032}
					target := cursorPoint{888, 476}
					start := cursorPoint{887, 476}
					pos := start
					var moves, actions, reads int
					var queued time.Time
					report := ports.ActionReport{Verification: "unverified"}
					a := ports.Action{Action: action, Point: ports.Point{X: .463, Y: .449}, Delta: -120, Modifiers: []string{"Shift"}, Report: &report}
					io := pointerIO{
						screen: func() winRect { return screen },
						clip: func() (winRect, bool) {
							if tc.name == "clip" {
								return winRect{0, 0, 888, 1080}, true
							}
							return screen, true
						},
						gate: func(down bool) ports.GUIError {
							if down {
								t.Fatal("button not held")
							}
							if moves != 0 && tc.name == "capture_or_focus_changed" {
								return "ERR_WINDOW_NOT_FOCUSED"
							}
							return ""
						},
						hit:     func(at cursorPoint) bool { return at == target && !(moves != 0 && tc.name == "covered") },
						busy:    func() bool { return moves != 0 && tc.name == "modifier_changed" },
						pressed: func() bool { return moves != 0 && tc.name == "button_changed" },
						cursor: func() (cursorPoint, bool) {
							if moves == 0 {
								return pos, true
							}
							reads++
							switch tc.name {
							case "queued":
								if time.Since(queued) >= 5*time.Millisecond {
									pos = target
								}
							case "delayed_beyond_timeout":
								if time.Since(queued) >= 85*time.Millisecond {
									pos = target
								}
							case "late_matching_read":
								time.Sleep(81 * time.Millisecond)
								pos = target
							case "reverted":
								if reads >= 2 {
									pos = start
								}
							}
							return pos, true
						},
						send: func(events []winInput) int {
							if events[0].Flags == absoluteMoveFlags {
								moves++
								if len(events) != 1 || moves != 1 || decodePoint(screen, events[0]) != target {
									t.Fatal("invalid move or replay")
								}
								queued = time.Now()
								switch tc.name {
								case "stuck", "queued", "delayed_beyond_timeout", "late_matching_read":
								case "one_pixel_off":
									pos = cursorPoint{889, 476}
								case "cancelled":
									cancel()
								default:
									pos = target
								}
								return 1
							}
							actions++
							if pos != target || reads < 2 || len(events) < 3 || events[0] != keyInput(16, 0, 0) || events[len(events)-1] != keyInput(16, 0, 2) {
								t.Fatal("action before confirmation or unbalanced modifier")
							}
							flags := map[string][]uint32{"click": {2, 4}, "right_click": {8, 16}, "middle_click": {32, 64}, "double_click": {2, 4, 2, 4}, "scroll": {0x800}}[action]
							if len(events) != len(flags)+2 {
								t.Fatal(events)
							}
							for j, f := range flags {
								if events[j+1].Flags != f {
									t.Fatal(events)
								}
							}
							if action == "scroll" && int32(events[1].Data) != -120 {
								t.Fatal("wrong delta")
							}
							return len(events)
						},
					}
					code := runPointer(ctx, io, client, a)
					if code != tc.code || report.PointerReason != tc.reason || actions != tc.count || report.Verification != "unverified" || moves != 1 && tc.name != "clip" || moves != 0 && tc.name == "clip" {
						t.Fatalf("code=%s reason=%q actions=%d moves=%d", code, report.PointerReason, actions, moves)
					}
					if tc.name == "delayed_beyond_timeout" {
						time.Sleep(10 * time.Millisecond)
						if after, _ := io.cursor(); after != target || actions != 0 {
							t.Fatal("late move must not trigger an action")
						}
					}
				})
			})
		}
	}
}

func TestPartialPointBatchReleasesOnlyAcceptedPrefix(t *testing.T) {
	a := ports.Action{Action: "double_click", Modifiers: []string{"Shift"}}
	calls := 0
	result := sendBatch(func(batch []winInput) int {
		calls++
		if calls == 1 {
			return 2
		}
		if calls != 2 || len(batch) != 2 || batch[0].Flags != 4 || batch[1] != keyInput(16, 0, 2) {
			t.Fatal(batch)
		}
		return 2
	}, pointBatch(a))
	if result != "ERR_OUTCOME_UNKNOWN" || calls != 2 {
		t.Fatal(result, calls)
	}
}

func TestOnePixelEncoding(t *testing.T) {
	// Check every adjacent pair along each axis, not just a selected
	// example. This tests the encoding model, not delivery by Windows.
	for _, size := range []int32{1080, 1920, 3440, 1440, 3840, 5360, 7680, 65536} {
		screen := winRect{-1920, -360, size - 1920, size - 360}
		var prev winInput
		for i := int32(0); i < size; i++ {
			at := cursorPoint{screen.l + i, screen.t + i}
			move, err := absoluteMove(screen, at)
			if err != "" || decodePoint(screen, move) != at || i > 0 && (move.X <= prev.X || move.Y <= prev.Y) {
				t.Fatalf("adjacent pixel collapsed at width %d index %d", size, i)
			}
			prev = move
		}
	}
}

func TestUnrepresentablePixelRefusedBeforeMotion(t *testing.T) {
	screen := winRect{0, 0, 65537, 1080}
	io := pointerIO{
		screen: func() winRect { return screen },
		clip:   func() (winRect, bool) { return screen, true },
		hit:    func(cursorPoint) bool { return true },
		send:   func([]winInput) int { t.Fatal("motion sent despite quantization mismatch"); return 0 },
	}
	report := new(ports.ActionReport)
	// X=32769 shares X=32768's bucket on a 65537-pixel desktop.
	a := ports.Action{Action: "drag", Report: report, Path: []ports.Point{{X: 0, Y: .5}, {X: .5, Y: .5}}}
	if got := runPointer(t.Context(), io, winRect{32768, 0, 32770, 10}, a); got != "ERR_POINTER_MISMATCH" || report.PointerReason != "unrepresentable" {
		t.Fatal(got, report)
	}
}
