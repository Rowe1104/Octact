package main

import (
	"context"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// The fixture owns a private desktop. Never use the system clipboard in
// tests, even for synthetic data.
func TestInvitationCopy(t *testing.T) {
	d := fixture(t)
	d.run(func() {
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		ready := make(chan bool, 1)
		read := func(h uintptr) string {
			var text [128]uint16
			user.NewProc("SendMessageW").Call(h, 13, uintptr(len(text)), uintptr(unsafe.Pointer(&text[0])))
			return syscall.UTF16ToString(text[:])
		}
		calls, step := 0, 0
		callback := syscall.NewCallback(func(_ uintptr, _ uint32, id, _ uintptr) uintptr {
			h := win("FindWindowW", uintptr(unsafe.Pointer(wideText("STATIC"))), uintptr(unsafe.Pointer(wideText("Octact · 安全输入"))))
			if h == 0 || windowPID(h) != uint32(syscall.Getpid()) {
				return 0
			}
			yes := win("GetDlgItem", h, 1)
			header := win("FindWindowExW", h, 0, uintptr(unsafe.Pointer(wideText("STATIC"))), 0)
			switch step {
			case 0:
				if read(yes) != "复制邀请" || calls != 0 {
					t.Error("button or automatic copy")
				}
				win("SendMessageW", yes, 0xf5, 0, 0)
			case 1:
				if calls != 1 || !strings.HasPrefix(read(header), "复制失败") {
					t.Error("missing failure feedback")
				}
				win("SetFocus", yes)
				win("PostMessageW", yes, 256, 13, 0)
			case 2:
				if calls != 2 || !strings.HasPrefix(read(header), "已复制") {
					t.Error("missing keyboard feedback")
				}
				win("PostMessageW", h, 16, 0, 0)
			}
			step++
			return 0
		})
		timer := win("SetTimer", 0, 0, 80, callback)
		defer win("KillTimer", 0, timer)
		privateInput(ctx, "reveal", "sample-private-value", ready, func(h uintptr) bool {
			calls++
			return calls == 2 && read(h) == "sample-private-value"
		})
		if step < 3 || calls != 2 {
			t.Errorf("copy actions = %d, steps = %d", calls, step)
		}
	})
}
