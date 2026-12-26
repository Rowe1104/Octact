package main

import (
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// macOS supplies TMPDIR under /var or /tmp. Only normalize the system
// alias itself. The caller still requires every other component to match.
func (platform) UpdateDirectory(dir string) string {
	for _, root := range []string{"/var", "/tmp"} {
		if strings.HasPrefix(dir, root+"/") {
			if dst, e := os.Readlink(root); e == nil && (dst == "private"+root || dst == "/private"+root) {
				return "/private" + dir
			}
		}
	}
	return dir
}

func (platform) UpdateLock(path string, exclusive bool) (*os.File, error) {
	f, e := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW, 0)
	if e != nil {
		return nil, e
	}
	how := unix.LOCK_SH
	if exclusive {
		how = unix.LOCK_EX
	}
	if e = unix.Flock(int(f.Fd()), how|unix.LOCK_NB); e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}
func (platform) UpdateSafe(f *os.File) bool {
	var st unix.Stat_t
	return unix.Fstat(int(f.Fd()), &st) == nil && st.Uid == uint32(os.Geteuid()) && st.Mode&0022 == 0 && (st.Mode&unix.S_IFMT == unix.S_IFDIR || st.Nlink == 1)
}
func (platform) UpdateMove(from *os.File, src string, to *os.File, dst string) error {
	if e := unix.RenameatxNp(int(from.Fd()), src, int(to.Fd()), dst, unix.RENAME_EXCL); e != nil {
		return e
	}
	if e := to.Sync(); e != nil {
		return e
	}
	return from.Sync()
}
