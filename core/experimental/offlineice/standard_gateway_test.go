//go:build octact_native && octact_ice_lab

package offlineice

import (
	"crypto/rand"
	"net/netip"
	"path/filepath"
	"testing"
	"time"
)

type reservation struct {
	Front  addr
	Public [2]addr
	Round  string
	Until  int64
}

func probeCount(mode string) int64 {
	switch mode {
	case "disabled", "expired", "unapproved", "wrongpin":
		return 0
	default:
		return 2
	}
}

// The gateway owns and approves two ports before either client can observe
// them. Its forwarding table is built only from private binding declarations.
func runGateway(t *testing.T, m medium, ip netip.Addr, mode string) {
	g := mappedIP(t, mode, [2]addr{}, ip, false)
	g.front = labSocket(t, ip)
	service := openMedium(t, filepath.Join(m.root.Name(), "service"))
	service.put("sources", g.public)
	service.get("server", &g.backend)
	var bindings [2]addr
	m.get("b-bound", &bindings[0])
	m.get("a-bound", &bindings[1])
	validPair(t, ip, bindings)
	front := endpoint(g.front.LocalAddr())
	validPair(t, ip, [2]addr{front, g.backend})
	g.forward([2]*child{{bound: bindings[0]}, {bound: bindings[1]}})
	g.wg.Go(func() {
		var seen [2]bool
		var buf [29]byte
		for {
			n, src, err := g.front.ReadFromUDPAddrPort(buf[:])
			if err != nil {
				return
			}
			i := 0
			if src != bindings[0] {
				i = 1
			}
			if src != bindings[i] || seen[i] || n != 28 {
				g.bad.Add(1)
				continue
			}
			seen[i] = true
			g.arrivals.Add(1)
			if _, err = g.ports[i].WriteToUDPAddrPort(buf[:n], g.backend); err != nil {
				g.bad.Add(1)
				continue
			}
			g.bindings.Add(1)
		}
	})
	permit := reservation{front, g.public, digest([]byte(rand.Text())), time.Now().Add(30 * time.Second).Unix()}
	switch mode {
	case "expired":
		permit.Until = time.Now().Unix()
	case "mismatch":
		// Both authorized ports exist but differ from the observed sources.
		for i, c := range g.changed {
			permit.Public[i] = endpoint(c.LocalAddr())
		}
	}
	m.put("reservation", permit)
	if mode == "drift" {
		m.wait("drift")
		g.drift.Store(true)
		m.put("shifted", true)
	}
	var b, a result
	m.get("b-done", &b)
	m.get("a-done", &a)
	g.close()
	g.verifyObservation(t, probeCount(mode))
	service.put("stop-server", true)
	path := mode == "standard" || mode == "drift"
	checks := path || mode == "dependent" || mode == "block"
	if (g.checks.Load() > 0) != checks || (g.data.Load() > 0) != path || (g.shifted.Load() > 0) != g.drift.Load() ||
		g.block && g.dropped.Load() == 0 || g.drift.Load() && a.Filtered+b.Filtered == 0 {
		t.Fatal("unexpected traffic at gateway")
	}
	m.put("shift-count", g.shifted.Load())
}
