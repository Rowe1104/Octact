//go:build octact_native && octact_ice_lab && (darwin || linux)

package p3field

import (
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

// Unix retains the existing Go interface reader.
func (Host) Snapshot() ports.FieldSnapshot { return nil }

func (Host) Scratch() (string, error) {
	if os.Geteuid() == 0 || !filepath.IsAbs(os.TempDir()) {
		return "", os.ErrPermission
	}
	return os.MkdirTemp("", "octact-p3-")
}

func (Host) Private(path string, dir bool) error {
	var st unix.Stat_t
	if unix.Lstat(path, &st) != nil || st.Uid != uint32(os.Geteuid()) {
		return os.ErrPermission
	}
	mode := uint32(st.Mode)
	if dir && mode == unix.S_IFDIR|0700 || !dir && mode == unix.S_IFREG|0600 && st.Nlink == 1 {
		return nil
	}
	return os.ErrPermission
}

func (Host) Lock(path string) (io.Closer, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (Host) Replace(temp, target string) error {
	dir, err := os.Open(filepath.Dir(target))
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = os.Rename(temp, target); err != nil {
		return err
	}
	return dir.Sync()
}
