//go:build octact_native && octact_ice_lab

package offlineice

import (
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/pion/stun/v4"
)

// One socket per published port. A packet from bound A to published B
// is forwarded to bound B from published A. Never learn a forwarding target.
type gateway struct {
	public                              [2]addr
	ports                               [2]*net.UDPConn
	changed                             *net.UDPConn
	drift                               atomic.Bool
	opened                              [2]atomic.Bool
	block                               bool
	bad, checks, data, dropped, shifted atomic.Int64
	wg                                  sync.WaitGroup
	once                                sync.Once
}

func mapped(t *testing.T, mode string, ports [2]addr) *gateway {
	g := &gateway{block: mode == "block" || mode == "cancel"}
	g.drift.Store(mode == "dependent")
	listen := func(a addr) *net.UDPConn {
		if !a.IsValid() {
			a = netip.AddrPortFrom(loop, 0)
		}
		c, err := net.ListenUDP("udp4", udp(a))
		if err != nil {
			t.Fatal("gateway bind")
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	for i := range ports {
		g.ports[i] = listen(ports[i])
		g.public[i] = endpoint(g.ports[i].LocalAddr())
	}
	g.changed = listen(addr{})
	t.Cleanup(g.close)
	return g
}

func (g *gateway) forward(ends [2]*child) {
	for i := range ends {
		g.wg.Go(func() {
			var buf [65536]byte
			for {
				n, src, err := g.ports[i].ReadFromUDPAddrPort(buf[:])
				if err != nil {
					return
				}
				if src != ends[1-i].bound {
					g.bad.Add(1)
					continue
				}
				if stun.IsMessage(buf[:n]) {
					g.checks.Add(1)
				} else {
					g.data.Add(1)
				}
				// Each simulated mapping admits a return packet only after
				// its owner has sent to the other published endpoint.
				g.opened[1-i].Store(true)
				if g.block || !g.opened[i].Load() {
					g.dropped.Add(1)
					continue
				}
				out := g.ports[1-i]
				if g.drift.Load() {
					out = g.changed
					g.shifted.Add(1)
				}
				if _, err := out.WriteToUDPAddrPort(buf[:n], ends[i].bound); err != nil {
					g.bad.Add(1)
				}
			}
		})
	}
}

func (g *gateway) close() {
	g.once.Do(func() {
		for _, c := range g.ports {
			c.Close()
		}
		g.wg.Wait()
		g.changed.Close()
	})
}
