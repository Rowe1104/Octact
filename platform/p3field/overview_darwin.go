//go:build octact_native && octact_ice_lab

package p3field

import (
	"os"

	"golang.org/x/sys/unix"
)

func (Host) Overview(dir string) (uint64, uint64, uint64, uint64, error) {
	total, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0, 0, 0, 0, err
	}
	pages, err := unix.SysctlUint32("vm.page_free_count")
	if err != nil {
		return 0, 0, 0, 0, err
	}
	var fs unix.Statfs_t
	err = unix.Statfs(dir, &fs)
	return total, uint64(pages) * uint64(os.Getpagesize()), fs.Blocks * uint64(fs.Bsize), fs.Bavail * uint64(fs.Bsize), err
}
