//go:build octact_native

package syncdisk

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

type Disk struct{}

func (Disk) TryLock(f *os.File) (bool, error) {
	return tryLock(f, windows.LOCKFILE_EXCLUSIVE_LOCK)
}

func (Disk) TryReadLock(f *os.File) (bool, error) {
	return tryLock(f, 0)
}

func tryLock(f *os.File, mode uint32) (bool, error) {
	// Lock beyond the bounded record or receiver manifest to allow reads.
	ov := windows.Overlapped{Offset: 1 << 30}
	err := windows.LockFileEx(windows.Handle(f.Fd()), mode|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ov)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return err == nil, err
}

func (Disk) Links(f *os.File) (uint64, error) {
	var st windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &st)
	return uint64(st.NumberOfLinks), err
}

func (Disk) Identity(f *os.File) ([2]uint64, error) {
	var st windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &st)
	return [2]uint64{uint64(st.VolumeSerialNumber), uint64(st.FileIndexHigh)<<32 | uint64(st.FileIndexLow)}, err
}

// No directory fsync here. Request write-through on the moves themselves
// and never allow a copy fallback.
func (Disk) SyncDir(*os.File) error { return nil }

func (Disk) Publish(dir *os.File, from, to string) error {
	return move(dir, from, to, windows.MOVEFILE_WRITE_THROUGH)
}

func (Disk) Checkpoint(dir *os.File, from, to string) error {
	return move(dir, from, to, windows.MOVEFILE_WRITE_THROUGH|windows.MOVEFILE_REPLACE_EXISTING)
}

func move(dir *os.File, from, to string, flags uint32) error {
	src, err := windows.UTF16PtrFromString(filepath.Join(dir.Name(), from))
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(filepath.Join(dir.Name(), to))
	if err != nil {
		return err
	}
	return windows.MoveFileEx(src, dst, flags)
}

func (Disk) Space(dir string) (uint64, uint64, error) {
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0, err
	}
	var available, total uint64
	err = windows.GetDiskFreeSpaceEx(name, &available, &total, nil)
	return available, total, err
}

func (Disk) Allocated(f *os.File) (uint64, error) {
	// FILE_STANDARD_INFO starts with AllocationSize (LARGE_INTEGER).
	var info [24]byte
	if err := windows.GetFileInformationByHandleEx(windows.Handle(f.Fd()), windows.FileStandardInfo, &info[0], uint32(len(info))); err != nil {
		return 0, err
	}
	n := binary.LittleEndian.Uint64(info[:])
	if int64(n) < 0 {
		return 0, os.ErrInvalid
	}
	return n, nil
}
