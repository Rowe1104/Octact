package main

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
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

func mockWebView(onMessage func(string)) *webCOM {
	view := &webCOM{table: new([80]uintptr)}
	view.table[33] = syscall.NewCallback(func(_ *webCOM, ptr *uint16) uintptr {
		var n int
		for ; n < 1024; n++ {
			if *(*uint16)(unsafe.Add(unsafe.Pointer(ptr), n*2)) == 0 {
				break
			}
		}
		onMessage(syscall.UTF16ToString(unsafe.Slice(ptr, n)))
		return 0
	})
	return view
}

func TestWebSurfaceDeliverFairnessAndReentrant(t *testing.T) {
	var got []string
	wakes := 0
	s := webSurface{ctx: t.Context(), received: true, postWake: func() bool { wakes++; return true }}
	s.view = mockWebView(func(text string) {
		got = append(got, text)
		// Keep replenishing the queue, including a nested pump during COM.
		if len(got) <= deliverBatchLimit*3 {
			s.Deliver(fmt.Sprint(len(got) + deliverBatchLimit))
			s.drainDeliveries()
		}
	})
	for i := range deliverBatchLimit + 1 {
		s.Deliver(fmt.Sprint(i))
	}
	if wakes != 1 {
		t.Fatalf("expected one coalesced wake, got %d", wakes)
	}
	for round := range 5 {
		s.drainDeliveries()
		if want := min((round+1)*deliverBatchLimit, 4*deliverBatchLimit+1); len(got) != want {
			t.Fatalf("turn %d delivered total=%d want=%d", round, len(got), want)
		}
	}
	for i, text := range got {
		if text != fmt.Sprint(i) {
			t.Fatalf("FIFO at %d: got %q", i, text)
		}
	}
}

func TestWebSurfaceDeliverFailedPostAndContinuation(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// A private message-only window exercises real Win32 timers without a
	// visible desktop, a tray icon, or WebView2.
	hwnd := win("CreateWindowExW", 0, uintptr(unsafe.Pointer(wideText("STATIC"))), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, 0, 0)
	if hwnd == 0 {
		t.Fatal("CreateWindowExW(HWND_MESSAGE)")
	}
	defer win("DestroyWindow", hwnd)
	if win("SetTimer", hwnd, deliverWatchdog, 20, 0) == 0 {
		t.Fatal("SetTimer")
	}
	defer win("KillTimer", hwnd, deliverWatchdog)
	defer win("KillTimer", hwnd, deliverContinue)
	var attempts int
	s := webSurface{ctx: t.Context(), hwnd: hwnd, received: true, postWake: func() bool { attempts++; return false }}
	var got []string
	s.view = mockWebView(func(text string) { got = append(got, text) })
	await := func(n int) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && len(got) < n {
			var m nativeMessage
			if win("PeekMessageW", uintptr(unsafe.Pointer(&m)), hwnd, 0x113, 0x113, 1) == 0 {
				time.Sleep(time.Millisecond)
				continue
			}
			s.deliveryMessage(m)
		}
		if len(got) != n {
			t.Fatalf("got %d, want %d after failed post", len(got), n)
		}
	}
	s.Deliver("only-one")
	await(1)
	if got[0] != "only-one" || attempts != 1 {
		t.Fatalf("failed post did not recover independently: got=%v attempts=%d", got, attempts)
	}
	for i := range deliverBatchLimit + 2 {
		s.Deliver(fmt.Sprint(i))
	}
	await(1 + deliverBatchLimit)
	if !s.deliverPosted {
		t.Fatal("missing lower priority continuation")
	}
	await(1 + deliverBatchLimit + 2)
	if attempts != 2 || len(s.deliverQueue) != 0 || s.deliverPosted {
		t.Fatalf("attempts=%d queue=%d posted=%v", attempts, len(s.deliverQueue), s.deliverPosted)
	}
}

func TestWebSurfaceDeliverConcurrentAndEarlyMessages(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var got []string
	var wakes atomic.Int32
	s := webSurface{ctx: ctx, postWake: func() bool { wakes.Add(1); return true }}
	s.Deliver("early")
	s.drainDeliveries()
	s.view = mockWebView(func(text string) { got = append(got, text) })
	s.drainDeliveries()
	if len(s.deliverQueue) != 1 || len(got) != 0 {
		t.Fatal("lost early message or delivered before bridge ready")
	}
	s.received = true
	s.deliverMu.Lock()
	s.scheduleDeliveryLocked()
	s.deliverMu.Unlock()

	const producers, perProducer = 4, 32
	var wg sync.WaitGroup
	for p := range producers {
		wg.Go(func() {
			for i := range perProducer {
				s.Deliver(fmt.Sprintf("p%d-%d", p, i))
			}
		})
	}
	for range producers {
		s.drainDeliveries()
	}
	wg.Wait()
	for range 1 + producers*perProducer/deliverBatchLimit {
		s.drainDeliveries()
	}
	if len(got) != 1+producers*perProducer || got[0] != "early" || wakes.Load() < 2 {
		t.Fatalf("got %d messages, wakes=%d", len(got), wakes.Load())
	}
	seen := [producers]int{}
	for _, msg := range got[1:] {
		var p, i int
		if _, err := fmt.Sscanf(msg, "p%d-%d", &p, &i); err != nil || p < 0 || p >= producers || i != seen[p] {
			t.Fatalf("out of order or duplicated: %q counts=%v", msg, seen)
		}
		seen[p]++
	}
	for _, n := range seen {
		if n != perProducer {
			t.Fatalf("missing messages: %v", seen)
		}
	}
}

func TestWebSurfaceDeliverStopAndOverflow(t *testing.T) {
	for _, reason := range []string{"cancel", "quit", "close", "overflow"} {
		t.Run(reason, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s := webSurface{ctx: ctx, received: true, postWake: func() bool { return false }}
			var got []string
			s.view = mockWebView(func(text string) {
				got = append(got, text)
				switch reason {
				case "cancel":
					cancel()
				case "quit":
					s.ForceQuit()
				case "close":
					s.closeDeliveries()
				case "overflow":
					for range deliverQueueCap + 1 {
						s.Deliver("overflow")
					}
				}
			})
			s.Deliver("first")
			s.Deliver("second")
			s.deliveryMessage(nativeMessage{kind: 0x113, wp: deliverWatchdog})
			s.Deliver("after stop")
			s.drainDeliveries()
			if !slices.Equal(got, []string{"first"}) || !s.deliverClosed || s.deliverQueue != nil || s.deliverPosted || s.deliverDraining {
				t.Fatalf("residue or post-stop delivery: got=%v pending=%d", got, len(s.deliverQueue))
			}
			if (s.deliverErr != nil) != (reason == "overflow") || reason == "overflow" && !s.tray.force.Load() {
				t.Fatalf("unexpected delivery failure: %v force=%v", s.deliverErr, s.tray.force.Load())
			}
		})
	}
}
