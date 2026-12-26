package main

import (
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"octact/core/ports"
)

func TestNativeExclusiveHalfClose(t *testing.T) {
	p := platform{}
	connect := func() (ports.Stream, ports.Stream) {
		l, err := p.Listen(t.Context(), 0)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		ep := l.(exclusive).Addr().(*net.TCPAddr).AddrPort()
		if ep.Addr() != netip.MustParseAddr("127.0.0.1") {
			t.Fatal(ep)
		}
		if second, err := p.Listen(t.Context(), ep.Port()); err == nil {
			second.Close()
			t.Fatal("port reused")
		}
		c, err := p.Dial(t.Context(), ep)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		d, err := l.Accept()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return c, d
	}
	a, left := connect()
	right, b := connect()
	done := make(chan struct{})
	go func() { ports.Forward(left, right, func(bool) error { return nil }); close(done) }()
	for _, pair := range [][2]ports.Stream{{a, b}, {b, a}} {
		pair[1].(*net.TCPConn).SetReadDeadline(time.Now().Add(3 * time.Second))
		if _, err := pair[0].Write([]byte("回环")); err != nil {
			t.Fatal(err)
		}
		if err := pair[0].CloseWrite(); err != nil {
			t.Fatal(err)
		}
		if data, err := io.ReadAll(pair[1]); err != nil || string(data) != "回环" {
			t.Fatal(data, err)
		}
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("relay leak")
	}
	t.Log("two exclusive loopback sockets, both FIN directions, relay drained")
}
