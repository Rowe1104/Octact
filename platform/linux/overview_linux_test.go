package main

import "testing"

func TestParseMemAvailableAndLinuxOverview(t *testing.T) {
	sample := "MemTotal:       16384000 kB\nMemFree:          512000 kB\nMemAvailable:   12288000 kB\nBuffers:          256000 kB\n"
	got, ok := parseMemAvailable(sample)
	if !ok || got != 12288000*1024 {
		t.Fatalf("parseMemAvailable = %d (ok=%v), want %d", got, ok, 12288000*1024)
	}
	if _, ok := parseMemAvailable("MemTotal: 100 kB\nMemFree: 50 kB\n"); ok {
		t.Fatal("expected missing MemAvailable to return ok=false")
	}
	if _, ok := parseMemAvailable("MemAvailable: invalid kB\n"); ok {
		t.Fatal("expected invalid MemAvailable to return ok=false")
	}

	total, avail, disk, free, err := (platform{}).Overview(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if total == 0 || avail == 0 || avail > total || disk == 0 || free > disk {
		t.Fatalf("unexpected Overview values: total=%d avail=%d disk=%d free=%d", total, avail, disk, free)
	}
}
