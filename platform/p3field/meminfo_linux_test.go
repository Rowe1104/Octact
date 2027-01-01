//go:build octact_native && octact_ice_lab

package p3field

import (
	"os"
	"testing"
)

func TestFieldAvailableMemory(t *testing.T) {
	const total, free = 16384000 * 1024, 512000 * 1024
	const sample = "MemTotal: 16384000 kB\nMemFree: 512000 kB\nMemAvailable:   12288000 kB\n"
	for _, tc := range []struct {
		name, data string
		err        error
		want       uint64
	}{
		{"reclaimable", sample, nil, 12288000 * 1024},
		{"zero", "MemAvailable: 0 kB", nil, 0},
		{"cap", "MemAvailable: 16384001 kB", nil, total},
		{"overflow", "MemAvailable: 18014398509481984 kB", nil, total},
		{"missing", "MemFree: 512000 kB", nil, free},
		{"invalid", "MemAvailable: invalid kB", nil, free},
		{"unit", "MemAvailable: 42 MB", nil, free},
		{"read-error", sample, os.ErrPermission, free},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := availableMemory(total, free, func(path string) ([]byte, error) {
				if path != "/proc/meminfo" {
					t.Fatal("unexpected source")
				}
				return []byte(tc.data), tc.err
			})
			if got != tc.want {
				t.Fatalf("available bytes = %d, want %d", got, tc.want)
			}
		})
	}
}
