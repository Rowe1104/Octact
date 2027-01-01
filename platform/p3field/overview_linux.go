//go:build octact_native && octact_ice_lab

package p3field

import (
	"os"

	"golang.org/x/sys/unix"
)

func (Host) Overview(dir string) (uint64, uint64, uint64, uint64, error) {
	var info unix.Sysinfo_t
	if err := unix.Sysinfo(&info); err != nil {
		return 0, 0, 0, 0, err
	}
	var fs unix.Statfs_t
	if err := unix.Statfs(dir, &fs); err != nil {
		return 0, 0, 0, 0, err
	}
	unit := uint64(info.Unit)
	total := info.Totalram * unit
	available := availableMemory(total, info.Freeram*unit, os.ReadFile)
	return total, available, fs.Blocks * uint64(fs.Bsize), fs.Bavail * uint64(fs.Bsize), nil
}
