package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

var _ ports.Host = platform{}
var _ ports.GUIHost = platform{}

func (platform) Secure(dir string) error {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return os.ErrPermission
	}
	return nil
}

func (platform) CheckFile(path string) error {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
		return os.ErrPermission
	}
	stat := st.Sys().(*syscall.Stat_t)
	if stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		return os.ErrPermission
	}
	return nil
}

const getTerm = unix.TCGETS
const setTerm = unix.TCSETS

func (platform) IsExclusiveTTY() bool { _, err := unix.IoctlGetTermios(0, getTerm); return err == nil }

func (h platform) RevealSecret(ctx context.Context, b []byte) error {
	if !h.IsExclusiveTTY() || ctx.Err() != nil {
		return os.ErrPermission
	}
	tty, e := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if e != nil {
		return e
	}
	defer tty.Close()
	if _, e = tty.Write(b); e == nil {
		_, e = tty.WriteString("\n")
	}
	return e
}

func (h platform) ReadSecretLine(ctx context.Context, prompt string) ([]byte, error) {
	term, e := unix.IoctlGetTermios(0, getTerm)
	if e != nil {
		return nil, e
	}
	next := *term
	next.Lflag = next.Lflag&^unix.ECHO | unix.ICANON
	if e = unix.IoctlSetTermios(0, setTerm, &next); e != nil {
		return nil, e
	}
	defer unix.IoctlSetTermios(0, setTerm, term)
	if e = h.RevealSecret(ctx, []byte(prompt)); e != nil {
		return nil, e
	}
	poll := []unix.PollFd{{Fd: 0, Events: unix.POLLIN}}
	for ctx.Err() == nil {
		n, e := unix.Poll(poll, 100)
		if e == unix.EINTR {
			continue
		}
		if e != nil {
			return nil, e
		}
		if n == 0 {
			continue
		}
		b := make([]byte, 2051)
		n, e = unix.Read(0, b)
		if e != nil || n == 0 || b[n-1] != '\n' {
			clear(b)
			return nil, os.ErrInvalid
		}
		return b[:n], nil
	}
	return nil, ctx.Err()
}

func (platform) Desktop() string {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		return "wayland"
	}
	if os.Getenv("DISPLAY") != "" {
		return "x11"
	}
	if list, err := os.ReadDir("/tmp/.X11-unix"); err == nil && len(list) > 0 {
		return "x11"
	}
	if list, err := os.ReadDir("/run/systemd/sessions"); err == nil {
		for _, entry := range list {
			data, e := os.ReadFile(filepath.Join("/run/systemd/sessions", entry.Name()))
			if e != nil {
				continue
			}
			if strings.Contains(string(data), "TYPE=wayland") {
				return "wayland"
			}
			if strings.Contains(string(data), "TYPE=x11") {
				return "x11"
			}
		}
	}
	return "headless"
}
