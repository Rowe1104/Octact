//go:build arm64 && !ios

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Mode bits alone do not rule out an inherited macOS ACL. Ask the kernel
// for ATTR_CMN_EXTENDED_SECURITY on the open descriptor. With no ACL the
// result is just the byte count and an empty attrreference_t (sys/attr.h).
func checkACL(f *os.File) error {
	attrs := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: unix.ATTR_CMN_EXTENDED_SECURITY}
	var header [3]uint32
	_, _, errno := syscall.Syscall6(unix.SYS_FGETATTRLIST, f.Fd(), uintptr(unsafe.Pointer(&attrs)),
		uintptr(unsafe.Pointer(&header)), unsafe.Sizeof(header), 0, 0)
	if errno != 0 {
		return errno
	}
	if header[0] != uint32(unsafe.Sizeof(header)) || header[2] != 0 {
		return os.ErrPermission
	}
	return nil
}

func checkPrivate(f *os.File, dir bool) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	stat := st.Sys().(*syscall.Stat_t)
	if stat.Uid != uint32(os.Geteuid()) || dir && st.Mode() != os.ModeDir|0700 ||
		!dir && (st.Mode() != 0600 || stat.Nlink != 1) {
		return os.ErrPermission
	}
	return checkACL(f)
}

func checkPath(path string, dir bool) error {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return checkPrivate(f, dir)
}

func (platform) Secure(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return checkPath(dir, true)
}

func (platform) CheckFile(path string) error {
	if err := checkPath(filepath.Dir(path), true); err != nil {
		return err
	}
	return checkPath(path, false)
}

func (platform) Lock(path string) (io.Closer, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	if err = checkPrivate(f, false); err == nil {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	}
	if err == nil {
		err = checkIdentityDir(filepath.Dir(path))
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// A missing v2 config is only a fresh instance in an empty directory.
// Do not regenerate a token over a partial identity or a legacy layout.
func checkIdentityDir(dir string) error {
	_, err := os.Lstat(filepath.Join(dir, "config.json"))
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != "node.lock" {
			return errors.New("ERR_INVALID_CONFIG")
		}
	}
	return nil
}

func (h platform) Replace(temp, target string) error {
	if filepath.Dir(temp) != filepath.Dir(target) {
		return os.ErrInvalid
	}
	if err := h.CheckFile(temp); err != nil {
		return err
	}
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
