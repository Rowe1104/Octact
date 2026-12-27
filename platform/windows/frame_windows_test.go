package main

import "testing"

func TestFrameHitZones(t *testing.T) {
	rect := winRect{-1200, -10, 0, 810}
	for _, tc := range []struct {
		x, y int32
		want uintptr
	}{
		{-1199, -9, 13}, {-1, -9, 14}, {-1199, 809, 16}, {-1, 809, 17},
		{-1196, 100, 10}, {-5, 100, 11}, {-500, -10, 12}, {-500, 806, 15},
		{-80, 15, 1}, {-200, 15, 1}, {-1195, 10, 1},
	} {
		if got := edgeHit(rect, tc.x, tc.y, 5); got != tc.want {
			t.Fatalf("%+v got %d", tc, got)
		}
		if edgeHit(rect, tc.x, tc.y, 0) != 1 {
			t.Fatal("maximized edge")
		}
	}
}
