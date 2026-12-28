package main

import (
	"context"
	"net/netip"
	"testing"
	"time"
)

func TestPhysicalUDPAndNotifications(t *testing.T) {
	n := platform{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- n.WatchNetwork(ctx, func() {}) }()
	// Route and socket setup only. Never send a datagram or mutate a route.
	dst := netip.MustParseAddr("223.5.5.5")
	o, err := selectOutbound(dst)
	if err == nil {
		c, err := n.ListenPhysical(ctx, dst, 0)
		if err != nil {
			t.Logf("physical socket unavailable (%T)", err)
		} else {
			defer c.Close()
			addr, e := netip.ParseAddrPort(c.LocalAddr().String())
			if e != nil || addr.Addr() != o.source {
				t.Fatal("source mismatch")
			}
			t.Log("physical UDP source verified")
		}
	} else {
		t.Log("no eligible physical route")
	}
	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Logf("notification fallback (%T)", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("watcher did not exit")
	}
}
