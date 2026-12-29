package main

import (
	"golang.org/x/sys/unix"
	"os"
)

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
	if e := unix.Renameat2(int(from.Fd()), src, int(to.Fd()), dst, unix.RENAME_NOREPLACE); e != nil {
		return e
	}
	if e := to.Sync(); e != nil {
		return e
	}
	return from.Sync()
}

func (platform) OpenUpdateTarget(target string) error {
	// Use the installed GTK runtime's GIO launcher, without invoking a shell.
	const gio = "/usr/bin/gio"
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer null.Close()
	child, err := os.StartProcess(gio, []string{gio, "open", target}, &os.ProcAttr{Dir: "/", Files: []*os.File{null, null, null}})
	if err != nil {
		return err
	}
	state, err := child.Wait()
	if err != nil {
		return err
	}
	if !state.Success() {
		return os.ErrInvalid
	}
	return nil
}
