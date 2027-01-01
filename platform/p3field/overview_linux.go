//go:build octact_native && octact_ice_lab

package p3field

import "golang.org/x/sys/unix"

func (Host) Overview(dir string) (uint64, uint64, uint64, uint64, error) {
	var info unix.Sysinfo_t
	if err := unix.Sysinfo(&info); err != nil {
		return 0, 0, 0, 0, err
	}
	var fs unix.Statfs_t
	err := unix.Statfs(dir, &fs)
	return info.Totalram * uint64(info.Unit), info.Freeram * uint64(info.Unit), fs.Blocks * uint64(fs.Bsize), fs.Bavail * uint64(fs.Bsize), err
}
