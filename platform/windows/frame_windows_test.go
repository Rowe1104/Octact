package main

import (
	"syscall"
	"testing"
)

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

func TestControllerBackground(t *testing.T) {
	var color uintptr
	var released int
	controller2 := &webCOM{table: new([80]uintptr)}
	controller2.table[27] = syscall.NewCallback(func(_ *webCOM, value uintptr) uintptr { color = value; return 0 })
	controller2.table[2] = syscall.NewCallback(func(_ *webCOM) uintptr { released++; return 1 })
	controller := &webCOM{table: new([80]uintptr)}
	controller.table[0] = syscall.NewCallback(func(_ *webCOM, _ *syscall.GUID, out **webCOM) uintptr {
		*out = controller2
		return 0
	})
	s := webSurface{controller: controller}
	for _, tc := range []struct {
		light bool
		want  uintptr
	}{{false, 0x1a1410ff}, {true, 0xfdfbfaff}} {
		s.light = tc.light
		if !s.setControllerBackground() || color != tc.want {
			t.Fatalf("light=%v: got %#x, want %#x", tc.light, color, tc.want)
		}
	}
	if released != 2 {
		t.Fatalf("released Controller2 %d times", released)
	}
}

func TestShellIconGroups(t *testing.T) {
	// Keep in sync with the IDs in packaging/release/icons.py.
	ids := [...]int{appIconID, trayDarkIconID, trayDarkActiveIconID, trayLightIconID, trayLightActiveIconID}
	if ids != [5]int{1, 2, 3, 4, 5} {
		t.Fatalf("unexpected shell icon group IDs %v", ids)
	}
}
