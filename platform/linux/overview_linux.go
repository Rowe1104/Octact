package main

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func parseMemAvailable(meminfo string) (uint64, bool) {
	for _, line := range strings.Split(meminfo, "\n") {
		if !strings.HasPrefix(line, "MemAvailable:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0, false
		}
		val, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return 0, false
		}
		if len(fields) >= 3 && strings.EqualFold(fields[2], "kB") {
			return val * 1024, true
		}
		return val, true
	}
	return 0, false
}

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
	total := sys.Totalram * unit
	avail := sys.Freeram * unit
	if raw, e := os.ReadFile("/proc/meminfo"); e == nil {
		if v, ok := parseMemAvailable(string(raw)); ok {
			avail = min(v, total)
		}
	}
	return total, avail, fs.Blocks * uint64(fs.Bsize), fs.Bavail * uint64(fs.Bsize), nil
}
