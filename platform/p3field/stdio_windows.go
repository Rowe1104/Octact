//go:build octact_native && octact_ice_lab

package p3field

import (
	"context"
	"os"
	"runtime"
	"time"

	"golang.org/x/sys/windows"
)

var cancelSync = windows.NewLazySystemDLL("kernel32.dll").NewProc("CancelSynchronousIo")

// Standard handles may be synchronous, including console reads. Keep the
// thread pinned until the cancellation callback has stopped. Retry to cover
// the gap between the context check and submission, never the I/O itself.
func transfer(ctx context.Context, f *os.File, op func([]byte) (int, error), p []byte) (int, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	thread, err := windows.OpenThread(windows.THREAD_TERMINATE, false, windows.GetCurrentThreadId())
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(thread)
	handle := windows.Handle(f.Fd())
	done, joined := make(chan struct{}), make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(joined)
		for {
			cancelSync.Call(uintptr(thread))
			// Also cover redirected overlapped pipes owned by this command.
			windows.CancelIoEx(handle, nil)
			select {
			case <-done:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	})
	defer func() {
		close(done)
		if !stop() {
			<-joined
		}
	}()
	if err = ctx.Err(); err != nil {
		return 0, err
	}
	n, err := op(p)
	if ctx.Err() != nil {
		return n, ctx.Err()
	}
	return n, err
}
func (Host) ReadInput(ctx context.Context, f *os.File, p []byte) (int, error) {
	return transfer(ctx, f, f.Read, p)
}
func (Host) WriteOutput(ctx context.Context, f *os.File, p []byte) (int, error) {
	return transfer(ctx, f, f.Write, p)
}
