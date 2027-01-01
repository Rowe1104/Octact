//go:build octact_native && octact_ice_lab

package p3field

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func (Host) Scratch() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return newRoot(exe)
}

func (Host) Overview(dir string) (uint64, uint64, uint64, uint64, error) {
	var info struct {
		Length, Load                                                     uint32
		Total, Available, Page, PageFree, Virtual, VirtualFree, Extended uint64
	}
	info.Length = uint32(unsafe.Sizeof(info))
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")
	if ok, _, err := proc.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		return 0, 0, 0, 0, err
	}
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	var total, free uint64
	err = windows.GetDiskFreeSpaceEx(path, &free, &total, nil)
	return info.Total, info.Available, total, free, err
}
