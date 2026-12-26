package main

import (
	"bytes"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"octact/core/ports"
)

type logFile struct {
	*handle
	security []byte
}

var getSecurity = syscall.NewLazyDLL("advapi32.dll").NewProc("GetKernelObjectSecurity")

func (f *logFile) permissions() ([]byte, error) {
	// OWNER | GROUP | DACL. Fail closed on an unreadable descriptor.
	var size uint32
	fd := f.Fd()
	defer runtime.KeepAlive(f)
	getSecurity.Call(fd, 7, 0, 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 || size > 256<<10 {
		return nil, os.ErrPermission
	}
	b := make([]byte, size)
	ok, _, err := getSecurity.Call(fd, 7, uintptr(unsafe.Pointer(&b[0])), uintptr(size), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return nil, err
	}
	return b[:size], nil
}

func (h *handle) ReadChild(name string) (ports.Handle, error) {
	child, err := h.openChild(name, syscall.GENERIC_READ, share|syscall.FILE_SHARE_DELETE)
	if err != nil {
		return nil, err
	}
	f := &logFile{handle: child.(*handle)}
	f.security, err = f.permissions()
	if err != nil || f.ID().Directory {
		f.Close()
		return nil, os.ErrPermission
	}
	return f, nil
}

func (f *logFile) ReadSize() (int64, error) {
	var info syscall.ByHandleFileInformation
	defer runtime.KeepAlive(f)
	b, err := f.permissions()
	if err != nil || !bytes.Equal(b, f.security) || syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info) != nil || info.NumberOfLinks != 1 || info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return 0, os.ErrPermission
	}
	return int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow), nil
}
