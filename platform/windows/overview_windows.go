package main

import (
	"syscall"
	"unsafe"
)

func (platform) Overview(dir string) (memory, available, disk, free uint64, err error) {
	var info struct {
		Length, Load                                                     uint32
		Total, Available, Page, PageFree, Virtual, VirtualFree, Extended uint64
	}
	info.Length = uint32(unsafe.Sizeof(info))
	if ok, _, e := kernel.NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		return 0, 0, 0, 0, e
	}
	p, e := syscall.UTF16PtrFromString(dir)
	if e != nil {
		return 0, 0, 0, 0, e
	}
	if ok, _, e := freeBytes.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&free)), uintptr(unsafe.Pointer(&disk)), 0); ok == 0 {
		return 0, 0, 0, 0, e
	}
	return info.Total, info.Available, disk, free, nil
}
