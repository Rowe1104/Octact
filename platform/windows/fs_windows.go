package main

import (
	"io"
	"os"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"octact/core/ports"
)

var _ ports.StateFS = platform{}

var (
	kernel     = syscall.NewLazyDLL("kernel32.dll")
	user       = syscall.NewLazyDLL("user32.dll")
	advapi     = syscall.NewLazyDLL("advapi32.dll")
	moveFileEx = kernel.NewProc("MoveFileExW")
	freeBytes  = kernel.NewProc("GetDiskFreeSpaceExW")
	convertSD  = advapi.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	security   = advapi.NewProc("GetKernelObjectSecurity")
)

const (
	share = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE
	flags = syscall.FILE_FLAG_BACKUP_SEMANTICS | syscall.FILE_FLAG_OPEN_REPARSE_POINT
)

func (platform) Lock(path string) (io.Closer, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

func (platform) Replace(temp, target string) error {
	a, err := syscall.UTF16PtrFromString(temp)
	if err != nil {
		return err
	}
	b, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	// MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH
	ok, _, err := moveFileEx.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), 1|8)
	if ok == 0 {
		return err
	}
	return nil
}

func currentUserSID() (string, error) {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return "", err
	}
	defer token.Close()
	u, err := token.GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String()
}

func freeDescriptor(sa *syscall.SecurityAttributes) {
	_, _ = syscall.LocalFree(syscall.Handle(sa.SecurityDescriptor))
}

func descriptor(f *os.File, mask uintptr) ([]byte, error) {
	b := make([]byte, 65536)
	var n uint32
	ok, _, err := security.Call(f.Fd(), mask, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&n)))
	runtime.KeepAlive(f)
	if ok == 0 || n > uint32(len(b)) || n < 20 {
		return nil, err
	}
	return b[:n], nil
}

type windowHandler struct {
	previous uintptr
	handle   func(nativeMessage) bool
}

var handlers sync.Map
var intercept = syscall.NewCallback(func(h, kind, wp, lp uintptr) uintptr {
	v, ok := handlers.Load(h)
	if !ok {
		return win("DefWindowProcW", h, kind, wp, lp)
	}
	hook := v.(windowHandler)
	if hook.handle(nativeMessage{hwnd: h, kind: uint32(kind), wp: wp, lp: lp}) {
		return 0
	}
	return win("CallWindowProcW", hook.previous, h, kind, wp, lp)
})

func subclass(h uintptr, handle func(nativeMessage) bool) func() {
	const wndProc = ^uintptr(3)
	old := win("SetWindowLongPtrW", h, wndProc, intercept)
	if old == 0 {
		return nil
	}
	handlers.Store(h, windowHandler{old, handle})
	return func() { win("SetWindowLongPtrW", h, wndProc, old); handlers.Delete(h) }
}

func visible(h uintptr) bool {
	if win("IsWindowVisible", h) == 0 {
		return false
	}
	return defaultDesktop()
}
