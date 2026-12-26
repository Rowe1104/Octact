package main

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// The lock is beyond the last permitted byte, so that hash reads and
// image mapping remain possible. The handle follows a renamed image.
func (platform) UpdateLock(path string, exclusive bool) (*os.File, error) {
	p, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	h, e := syscall.CreateFile(p, syscall.GENERIC_READ, share|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(h), path)
	how := uintptr(1)
	if exclusive {
		how |= 2
	}
	ov := syscall.Overlapped{OffsetHigh: 1}
	if ok, _, e := kernel.NewProc("LockFileEx").Call(uintptr(h), how, 0, 1, 0, uintptr(unsafe.Pointer(&ov))); ok == 0 {
		f.Close()
		return nil, e
	}
	return f, nil
}
func (platform) UpdateSafe(f *os.File) bool {
	var st syscall.ByHandleFileInformation
	return syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &st) == nil && st.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT == 0 && (st.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0 || st.NumberOfLinks == 1)
}
func (platform) PinUpdateImage(exe string) (func(), error) {
	return pinNative(exe, false, false)
}
func (platform) UpdateMove(from *os.File, src string, to *os.File, dst string) error {
	for _, d := range []*os.File{from, to} {
		release, e := pinNative(filepath.Clean(d.Name()), true, false)
		if e != nil {
			return e
		}
		defer release()
		pinned, e := os.Stat(d.Name())
		if e != nil {
			return e
		}
		opened, e := d.Stat()
		if e != nil || !os.SameFile(pinned, opened) {
			return os.ErrPermission
		}
	}
	a, e := syscall.UTF16PtrFromString(filepath.Join(from.Name(), src))
	if e != nil {
		return e
	}
	b, e := syscall.UTF16PtrFromString(filepath.Join(to.Name(), dst))
	if e != nil {
		return e
	}
	// MOVEFILE_WRITE_THROUGH only. Never replace a file created during preflight.
	ok, _, e := moveFileEx.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), 8)
	if ok == 0 {
		return e
	}
	return nil
}

func (platform) UpdateDialog(body string, confirm bool) bool {
	title, _ := syscall.UTF16PtrFromString("Octact · 本机更新")
	text, e := syscall.UTF16PtrFromString(body)
	if e != nil {
		return false
	}
	flags := uintptr(0x40)
	if confirm {
		flags = 0x134
	}
	// No owner. The daemon and emergency indicator keep their own UI threads.
	return win("MessageBoxW", 0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), flags) == 6
}
