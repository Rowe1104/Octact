package main

import (
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// Only query the IP Helper route table. No connect, DNS or active probe.
func TestLANSystemRoute(t *testing.T) {
	if ipHelper == nil || !filepath.IsAbs(ipHelper.Name) || filepath.Base(ipHelper.Name) != "iphlpapi.dll" {
		t.Fatal("IP helper must be loaded by absolute system path")
	}
	idx, e := strconv.Atoi(os.Getenv("OCTACT_TEST_LAN_INDEX"))
	dst, err := netip.ParseAddr(os.Getenv("OCTACT_TEST_LAN_PEER"))
	if e != nil || err != nil {
		t.Skip("provide physical interface index and non-local private destination for offline route check")
	}
	if !(platform{}).LANDirect(idx, dst) {
		t.Fatal("direct neighbor route missing")
	}
	if (platform{}).LANDirect(idx+1, dst) || (platform{}).LANDirect(idx, netip.MustParseAddr("127.0.0.1")) {
		t.Fatal("wrong interface or loopback accepted")
	}
	t.Log("non-local on-link lookup accepted; wrong interface rejected; no packets sent")
}
