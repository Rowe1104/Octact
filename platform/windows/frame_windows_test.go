package main

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"unsafe"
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

func TestCornerPolicy(t *testing.T) {
	for _, tc := range []struct {
		legacy, fail bool
		want         []uint32
	}{{true, false, nil}, {false, true, []uint32{2}}, {false, false, []uint32{2, 1, 2}}} {
		c := windowCorners{legacy: tc.legacy}
		var calls []uint32
		set := func(attr uintptr, value uint32) bool {
			if attr != 33 {
				t.Fatalf("corner attribute %d", attr)
			}
			calls = append(calls, value)
			return !tc.fail
		}
		for _, zoom := range []bool{false, false, true, true, false} {
			if c.native(zoom, set) != (!tc.legacy && !tc.fail) {
				t.Fatal("unexpected fallback")
			}
		}
		if !slices.Equal(calls, tc.want) {
			t.Fatalf("preferences %v, want %v", calls, tc.want)
		}
	}
	for dpi, want := range map[int32]int32{96: 8, 120: 10, 144: 12, 168: 14, 192: 16} {
		if got := cornerRadius(dpi); got != want {
			t.Fatalf("%d DPI radius %d", dpi, got)
		}
	}
}

// Exercise the Win10 path on newer hosts too. Use a hidden stock window so
// this test needs neither a WebView nor a running Octact node.
func TestCompatibilityRegion(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hwnd := win("CreateWindowExW", 0, uintptr(unsafe.Pointer(wideText("STATIC"))), 0,
		0x80000000, 0, 0, 720, 480, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Skip("cannot create a test window in this session")
	}
	defer win("DestroyWindow", hwnd)
	s := webSurface{hwnd: hwnd, corners: windowCorners{legacy: true}}
	region := gdiCall("CreateRectRgn", 0, 0, 0, 0)
	if region == 0 {
		t.Fatal("CreateRectRgn")
	}
	defer gdiCall("DeleteObject", region)
	for _, width := range []uintptr{720, 960} {
		win("SetWindowPos", hwnd, 0, 0, 0, width, 480, 0x14)
		s.syncCorners()
		if win("GetWindowRgn", hwnd, region) == 0 ||
			gdiCall("PtInRegion", region, 0, 0) != 0 ||
			gdiCall("PtInRegion", region, width-1, 240) == 0 {
			t.Fatalf("incorrect rounded region for width %d", width)
		}
	}
	s.clipWindow(true)
	if win("GetWindowRgn", hwnd, region) != 0 {
		t.Fatal("maximized region was not cleared")
	}
	s.clipWindow(false)
	if win("GetWindowRgn", hwnd, region) == 0 {
		t.Fatal("restored window has no region")
	}
}

func TestWebSurfaceDeliverNonBlockingAndFIFO(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var got []string
	var s webSurface
	s.ctx = ctx
	view := &webCOM{table: new([80]uintptr)}
	view.table[33] = syscall.NewCallback(func(_ *webCOM, ptr *uint16) uintptr {
		var n int
		for ; n < 1024; n++ {
			if *(*uint16)(unsafe.Add(unsafe.Pointer(ptr), n*2)) == 0 {
				break
			}
		}
		text := syscall.UTF16ToString(unsafe.Slice(ptr, n))
		got = append(got, text)
		if text == "msg-0" {
			// Verify re-entrant Deliver on the UI thread never deadlocks.
			s.Deliver("reentrant")
		}
		return 0
	})
	s.view = view

	const count = 64
	for i := range count {
		s.Deliver(fmt.Sprintf("msg-%d", i))
	}
	s.drainDeliveries()
	if len(got) != count+1 || got[0] != "msg-0" || got[count-1] != fmt.Sprintf("msg-%d", count-1) || got[count] != "reentrant" {
		t.Fatalf("unexpected delivery order: len=%d first=%q last=%q", len(got), got[0], got[len(got)-1])
	}

	cancel()
	s.Deliver("after-cancel")
	s.drainDeliveries()
	if len(got) != count+1 {
		t.Fatalf("delivered after cancel: %d", len(got))
	}
}
