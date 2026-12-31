//go:build arm64 && !ios

package main

import (
	"context"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

type transferDir struct{ *os.File }

func (platform) OpenTransferDirectory(path, instance string) (ports.TransferDirectory, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !utf8.ValidString(path) || strings.ContainsRune(path, utf8.RuneError) {
		return nil, os.ErrInvalid
	}
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW_ANY, 0)
	if err != nil {
		return nil, err
	}
	if checkPrivate(f, true) != nil || !separateDirectory(f, instance) {
		f.Close()
		return nil, os.ErrPermission
	}
	return transferDir{f}, nil
}

// Compare identities, including on case-insensitive volumes. Do not expose
// the home directory, the instance, its parents or its descendants.
func separateDirectory(f *os.File, instance string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	h, err := os.Stat(home)
	if err != nil {
		return false
	}
	d, err := f.Stat()
	if err != nil || os.SameFile(d, h) {
		return false
	}
	root, err := filepath.EvalSymlinks(instance)
	if err != nil {
		return false
	}
	state, err := os.Stat(root)
	if err != nil {
		return false
	}
	for path, excluded := range map[string]os.FileInfo{root: d, f.Name(): state} {
		for {
			st, err := os.Stat(path)
			if err != nil || os.SameFile(st, excluded) {
				return false
			}
			if filepath.Dir(path) == path {
				break
			}
			path = filepath.Dir(path)
		}
	}
	return true
}

func (d transferDir) open(name string, flags int) (*os.File, error) {
	fd, err := unix.Openat(int(d.Fd()), name, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func (d transferDir) OpenSource(name string) (*os.File, error) {
	if !ports.TransferLeaf(name) || checkPrivate(d.File, true) != nil {
		return nil, os.ErrPermission
	}
	f, err := d.open(name, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	if err := checkPrivate(f, false); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (d transferDir) Receive(ctx context.Context, name string, write func(io.Writer) error) (err error) {
	if !ports.TransferLeaf(name) || checkPrivate(d.File, true) != nil {
		return os.ErrPermission
	}
	fd := int(d.Fd())
	var entry unix.Stat_t
	if err := unix.Fstatat(fd, name, &entry, unix.AT_SYMLINK_NOFOLLOW); err != unix.ENOENT {
		return os.ErrPermission
	}
	temp := ".octact-" + rand.Text()
	f, err := d.open(temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL)
	if err != nil {
		return err
	}
	var held unix.Stat_t
	if err = unix.Fstat(int(f.Fd()), &held); err != nil {
		f.Close()
		unix.Unlinkat(fd, temp, 0)
		return err
	}
	sameEntry := func() bool {
		return unix.Fstatat(fd, temp, &entry, unix.AT_SYMLINK_NOFOLLOW) == nil && held.Dev == entry.Dev && held.Ino == entry.Ino
	}
	defer func() {
		if temp != "" && (!sameEntry() || unix.Unlinkat(fd, temp, 0) != nil) {
			err = os.ErrInvalid
		}
	}()
	if err = checkPrivate(f, false); err == nil {
		err = write(f)
	}
	if err == nil {
		err = f.Sync()
	}
	if err == nil && (checkPrivate(d.File, true) != nil || checkPrivate(f, false) != nil) {
		err = os.ErrPermission
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if !sameEntry() {
		return os.ErrPermission
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = unix.RenameatxNp(fd, temp, fd, name, unix.RENAME_EXCL); err != nil {
		return err
	}
	temp = ""
	return nil
}
