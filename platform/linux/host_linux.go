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

func (platform) IPC(dir string) ports.LocalIPC { return newLocalIPC(filepath.Join(dir, "run")) }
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

// The administrator provisions an independent binary 32-byte key.
// Never put its content on argv, in the environment or in the instance tree.
func (h platform) MasterKey(dir string, _ bool) (k [32]byte, e error) {
	path := os.Getenv("OCTACT_KEY_FILE")
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.HasPrefix(path, dir+"/") || h.CheckFile(path) != nil {
		return k, os.ErrPermission
	}
	data, e := os.ReadFile(path)
	defer clear(data)
	if e != nil || len(data) != 32 {
		return k, os.ErrPermission
	}
	copy(k[:], data)
	return k, nil
}
func (platform) Isolated() (ports.Executor, string, map[string]string) { return nil, "", nil }
func (platform) IsExclusiveTTY() bool                                  { _, err := unix.IoctlGetTermios(0, getTerm); return err == nil }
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
func (h platform) Review(ctx context.Context, action, detail string) bool {
	if desktop != nil {
		_, ok := desktop.Prompt(ctx, "confirm", "本机复核 · "+action+"\n"+detail)
		return ok && ctx.Err() == nil
	}
	b, e := h.ReadSecretLine(ctx, "Verify and type the full value for "+action+"\n"+detail)
	defer clear(b)
	return e == nil && strings.TrimSpace(string(b)) == detail
}

const getTerm = unix.TCGETS
const setTerm = unix.TCSETS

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
			if e != nil || strings.Contains(string(data), "TYPE=wayland") {
				return "wayland"
			}
			if strings.Contains(string(data), "TYPE=x11") {
				return "x11"
			}
		}
	}
	return "headless"
}
func (platform) Processes() (int, error) {
	list, e := os.ReadDir("/proc")
	n := 0
	for _, d := range list {
		if d.IsDir() && d.Name()[0] >= '0' && d.Name()[0] <= '9' {
			n++
		}
	}
	return n, e
}

func (platform) KeyDirectory() string { return filepath.Dir(os.Getenv("OCTACT_KEY_FILE")) }
