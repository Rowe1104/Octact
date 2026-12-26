package main

import (
	"os"
	"runtime"
	"strconv"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

type logFile struct {
	*handle
	original unix.Stat_t
}

func (h *handle) ReadChild(name string) (ports.Handle, error) {
	child, err := h.Child(name)
	if err != nil {
		return nil, err
	}
	defer child.Close()
	if child.ID().Directory {
		return nil, os.ErrPermission
	}
	fd, err := unix.Open("/proc/self/fd/"+strconv.Itoa(int(child.(*handle).Fd())), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	file, err := inspect(fd, h)
	if err != nil {
		return nil, err
	}
	f := &logFile{handle: file.(*handle)}
	if file.ID() != child.ID() || unix.Fstat(fd, &f.original) != nil {
		f.Close()
		return nil, os.ErrPermission
	}
	return f, nil
}

func (f *logFile) ReadSize() (int64, error) {
	var st unix.Stat_t
	defer runtime.KeepAlive(f)
	if unix.Fstat(int(f.Fd()), &st) != nil || st.Nlink != 1 || st.Uid != f.original.Uid || st.Gid != f.original.Gid || st.Mode != f.original.Mode {
		return 0, os.ErrPermission
	}
	return st.Size, nil
}
