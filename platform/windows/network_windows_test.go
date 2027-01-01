package main

import (
	"context"
	"net/netip"
	"sync"
	"sync/atomic"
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

func TestSourceWatchLifecycle(t *testing.T) {
	if activeSource(0, netip.MustParsePrefix("127.0.0.1/8")) || activeSource(1, netip.Prefix{}) {
		t.Fatal("invalid source")
	}
	var changes atomic.Int32
	stop, err := watchSourceChanges(func() { changes.Add(1) })
	if err != nil {
		t.Skipf("IP change notifications unavailable (%T)", err)
	}
	// Exercise the Go subscriber without mutating the adapter table.
	subscribers.Range(func(_, f any) bool { f.(func())(); return true })
	if changes.Load() == 0 {
		t.Error("missing subscriber")
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := stop(); err != nil {
				t.Errorf("stop watch (%T)", err)
			}
		})
	}
	wg.Wait()
	before := changes.Load()
	subscribers.Range(func(_, f any) bool { f.(func())(); return true })
	if changes.Load() != before {
		t.Fatal("subscriber survived stop")
	}
}
