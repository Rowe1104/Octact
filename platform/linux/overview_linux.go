package main

import "golang.org/x/sys/unix"

func (platform) Overview(dir string) (memory, available, disk, free uint64, err error) {
	var sys unix.Sysinfo_t
	var fs unix.Statfs_t
	if e := unix.Sysinfo(&sys); e != nil {
		return 0, 0, 0, 0, e
	}
	if e := unix.Statfs(dir, &fs); e != nil {
		return 0, 0, 0, 0, e
	}
	unit := uint64(sys.Unit)
	return sys.Totalram * unit, sys.Freeram * unit, fs.Blocks * uint64(fs.Bsize), fs.Bavail * uint64(fs.Bsize), nil
}
