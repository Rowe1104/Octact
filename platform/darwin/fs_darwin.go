package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

var _ ports.StateFS = platform{}
var _ ports.FileSystem = platform{}

func (platform) Lock(path string) (io.Closer, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (platform) Replace(temp, target string) error {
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

type handle struct {
	*os.File
	id ports.Identity
}

func (h *handle) ID() ports.Identity { return h.id }
func (h *handle) Names() ([]string, error) {
	fd, err := unix.Openat(int(h.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), ".")
	defer f.Close()
	return f.Readdirnames(-1)
}

func (platform) Volume(root string) (ports.Handle, error) {
	if root != "/" {
		return nil, os.ErrInvalid
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return inspect(fd, nil)
}
func (h *handle) Child(name string) (ports.Handle, error) {
	if !h.id.Directory || name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
		return nil, os.ErrInvalid
	}
	// Event-only access avoids opening special nodes for data transfer.
	fd, err := unix.Openat(int(h.Fd()), name, unix.O_EVTONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	return inspect(fd, h)
}

func inspect(fd int, parent *handle) (ports.Handle, error) {
	f := os.NewFile(uintptr(fd), "pinned")
	var st unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(fd, &st) != nil || unix.Fstatfs(fd, &fs) != nil {
		f.Close()
		return nil, os.ErrPermission
	}
	if fs.Flags&unix.MNT_LOCAL == 0 {
		f.Close()
		return nil, os.ErrPermission
	}
	id := ports.Identity{Volume: uint64(st.Dev), File: st.Ino, Directory: st.Mode&unix.S_IFMT == unix.S_IFDIR}
	if parent != nil && parent.id.Volume != id.Volume || !id.Directory && (st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1) {
		f.Close()
		return nil, os.ErrPermission
	}
	return &handle{f, id}, nil
}
