package main

import (
	"context"
	"image"
	"sync/atomic"
	"testing/synctest"
	"time"

	"octact/core/ports"
	"testing"
)

func TestOCRBoxRotation(t *testing.T) {
	frame := image.Rect(0, 0, 100, 60)
	if b := ocrBox([4]float32{20.5, 10.25, 10, 8}, frame, 0); b != image.Rect(20, 10, 31, 19) {
		t.Fatal(b)
	}
	if b := ocrBox([4]float32{60, 20, 10, 10}, frame, 90); b != image.Rect(50, 40, 60, 50) {
		t.Fatal(b)
	}
	if b := ocrBox([4]float32{-1, 10, 8, 12}, frame, 0); b != image.Rect(0, 10, 7, 22) {
		t.Fatal(b)
	}
}

type controlledOCRInfo struct {
	state                    atomic.Int32
	polls, cancels, releases atomic.Int32
}

func (f *controlledOCRInfo) readNumber(slot int) (int32, bool) {
	if slot != 7 {
		panic("not Status")
	}
	f.polls.Add(1)
	s := f.state.Load()
	return s, s >= 0
}
func (f *controlledOCRInfo) call(slot int, _ ...uintptr) bool {
	if slot != 9 {
		panic("not Cancel")
	}
	f.cancels.Add(1)
	return false // cancellation failed; the operation is still running
}
func (f *controlledOCRInfo) release() { f.releases.Add(1) }

func TestOCRWinRTDrain(t *testing.T) {
	for _, terminal := range []int32{1, 2, 3} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
			defer cancel()
			info := new(controlledOCRInfo)
			done := make(chan ports.GUIError, 1)
			go func() { done <- waitOCRTask(ctx, t.Context(), func() ocrAsyncInfo { return info }) }()
			synctest.Wait()
			time.Sleep(30 * time.Millisecond)
			synctest.Wait()
			if info.cancels.Load() != 1 {
				t.Fatal("cancel not requested exactly once")
			}
			info.state.Store(-1) // failed Status call
			time.Sleep(2 * time.Second)
			info.state.Store(99) // unrecognized status
			time.Sleep(2 * time.Second)
			info.state.Store(0)
			time.Sleep(time.Minute)
			synctest.Wait()
			if info.releases.Load() != 0 || info.cancels.Load() != 1 || info.polls.Load() > 90 {
				t.Fatal("early release, repeated cancel or unbounded polling")
			}
			info.state.Store(terminal)
			if code := <-done; code != "ERR_CANCELLED" || info.releases.Load() != 1 {
				t.Fatal(terminal, code)
			}
		})
	}
}
func TestOCRWinRTShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		life, stop := context.WithCancel(t.Context())
		defer stop()
		done := make(chan ports.GUIError, 1)
		info := new(controlledOCRInfo)
		info.state.Store(-1)
		var attempts atomic.Int32
		go func() {
			done <- waitOCRTask(ctx, life, func() ocrAsyncInfo {
				if attempts.Add(1) <= 3 {
					return nil
				}
				return info
			})
		}()
		synctest.Wait()
		cancel()
		time.Sleep(time.Minute)
		synctest.Wait()
		if info.releases.Load() != 0 || info.cancels.Load() != 1 || attempts.Load() != 4 {
			t.Fatal("lost IAsyncInfo after cancellation")
		}
		stop()
		if code := <-done; code != "ERR_CANCELLED" || info.releases.Load() != 1 {
			t.Fatal(code)
		}
	})
}
