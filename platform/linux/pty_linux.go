package main

import (
	"errors"
	"io"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

var _ ports.Terminals = executionHost{}

type tty struct {
	*group
	*os.File
}

func (t *tty) Resize(s ports.Size) error {
	raw, err := t.SyscallConn()
	if err != nil {
		return err
	}
	var resize error
	err = raw.Control(func(fd uintptr) {
		resize = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(s.Rows), Col: uint16(s.Cols)})
	})
	return errors.Join(err, resize)
}

func (t *tty) Read(data []byte) (int, error) {
	n, err := t.File.Read(data)
	if errors.Is(err, unix.EIO) {
		return n, io.EOF
	}
	return n, err
}

func slaveName(fd int) (string, error) {
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		return "", err
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		return "", err
	}
	return "/dev/pts/" + strconv.Itoa(n), nil
}

func (h executionHost) OpenTerminal(c ports.ManagedCommand, s ports.Size) (ports.Terminal, error) {
	const flags = unix.O_RDWR | unix.O_NOCTTY | unix.O_CLOEXEC
	fd, err := unix.Open("/dev/ptmx", flags|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	t := &tty{File: os.NewFile(uintptr(fd), "ptmx")}
	defer func() {
		if t.group == nil {
			t.File.Close()
		}
	}()
	name, err := slaveName(fd)
	if err != nil {
		return nil, err
	}
	slave, err := os.OpenFile(name, flags|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer slave.Close()
	if err = t.Resize(s); err != nil {
		return nil, err
	}
	t.group, err = h.start(c, slave)
	if err != nil {
		return nil, err
	}
	return t, nil
}
