//go:build octact_native && (linux || darwin)

package syncdisk

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

type Disk struct{}

func (Disk) TryLock(f *os.File) (bool, error) {
	return tryLock(f, unix.LOCK_EX)
}

func (Disk) TryReadLock(f *os.File) (bool, error) {
	return tryLock(f, unix.LOCK_SH)
}

func tryLock(f *os.File, mode int) (bool, error) {
	err := unix.Flock(int(f.Fd()), mode|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}

func (Disk) Links(f *os.File) (uint64, error) {
	var st unix.Stat_t
	err := unix.Fstat(int(f.Fd()), &st)
	return uint64(st.Nlink), err
}

func (Disk) Identity(f *os.File) ([2]uint64, error) {
	var st unix.Stat_t
	err := unix.Fstat(int(f.Fd()), &st)
	return [2]uint64{uint64(st.Dev), uint64(st.Ino)}, err
}

func (Disk) SyncDir(dir *os.File) error { return dir.Sync() }

func (Disk) Checkpoint(dir *os.File, from, to string) error {
	fd := int(dir.Fd())
	return unix.Renameat(fd, from, fd, to)
}

func (Disk) Space(dir string) (uint64, uint64, error) {
	var st unix.Statfs_t
	err := unix.Statfs(dir, &st)
	return st.Bavail * uint64(st.Bsize), st.Blocks * uint64(st.Bsize), err
}

func (Disk) Allocated(f *os.File) (uint64, error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return 0, err
	}
	if st.Blocks < 0 || uint64(st.Blocks) > ^uint64(0)/512 {
		return 0, os.ErrInvalid
	}
	return uint64(st.Blocks) * 512, nil
}

func (Disk) Private(f *os.File, root bool) error {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	if st.Mode&0077 != 0 || int(st.Uid) != os.Geteuid() {
		return os.ErrPermission
	}
	return nil
}

func NewPrivateTemp(parent, prefix string) (string, error) { return os.MkdirTemp(parent, prefix) }
