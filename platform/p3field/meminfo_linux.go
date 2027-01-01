//go:build octact_native && octact_ice_lab

package p3field

import (
	"strconv"
	"strings"
)

// Match the Linux node's estimate, including reclaimable cache. Sysinfo's
// unused RAM remains the fallback if procfs is unavailable or malformed.
func availableMemory(total, free uint64, readFile func(string) ([]byte, error)) uint64 {
	raw, err := readFile("/proc/meminfo")
	if err == nil {
		for line := range strings.SplitSeq(string(raw), "\n") {
			value, ok := strings.CutPrefix(line, "MemAvailable:")
			if !ok {
				continue
			}
			fields := strings.Fields(value)
			if len(fields) != 2 || fields[1] != "kB" {
				break
			}
			kb, err := strconv.ParseUint(fields[0], 10, 64)
			if err != nil {
				break
			}
			// Clamp before conversion to avoid wrapping a large value.
			if kb > total/1024 {
				return total
			}
			return kb * 1024
		}
	}
	return min(free, total)
}
