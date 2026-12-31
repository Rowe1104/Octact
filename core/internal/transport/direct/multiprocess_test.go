package direct

import (
	"net/netip"
	"testing"

	"octact/core/internal/config"
)

func directCases(t *testing.T, run func(*testing.T, string, netip.Addr)) {
	for _, ip := range []netip.Addr{loop4, netip.IPv6Loopback()} {
		for _, network := range []string{"tcp", "quic"} {
			t.Run(network+family(ip), func(t *testing.T) { run(t, network, ip) })
		}
	}
}

type processLink struct {
	from, to *childNode
	network  string
	addr     netip.AddrPort
}

func listenFor(from, to *childNode, network string, ip netip.Addr) processLink {
	from.t.Helper()
	addr := to.call(processCommand{Op: "listen", Peer: from.info.Status.NodeID}).Addr
	if addr.Addr() != ip || addr.Port() == 0 {
		from.t.Fatal("unexpected listener")
	}
	return processLink{from, to, network, addr}
}

func (l processLink) pair() {
	s := l.to.info.Status
	l.from.call(processCommand{Op: "pair", Host: config.Host{
		NodeID: s.NodeID, Alias: s.Name, Token: l.to.info.Token, LANAddr: l.addr.String(),
	}})
}

func (l processLink) check(op string) {
	l.from.t.Helper()
	r := l.from.call(processCommand{Op: op, Peer: l.to.info.Status.NodeID})
	if r.Outcome != "ok" || r.Result != (Result{Status: l.to.info.Status, Transport: l.network, Remote: l.addr}) {
		l.from.t.Fatalf("%s -> %s: wrong %s status, transport or endpoint", l.from.info.Status.Name, l.to.info.Status.Name, op)
	}
}

func (l processLink) hold() {
	l.to.call(processCommand{Op: "hold"})
	l.from.call(processCommand{Op: "begin", Peer: l.to.info.Status.NodeID})
	l.to.call(processCommand{Op: "entered"})
}

func (l processLink) rejectStale() {
	l.from.t.Helper()
	before := l.to.call(processCommand{Op: "calls"}).Calls
	r := l.from.call(processCommand{Op: "probe", Peer: l.to.info.Status.NodeID, Addr: l.addr})
	if r.Outcome != "auth" || r.Result != (Result{}) || l.to.call(processCommand{Op: "calls"}).Calls != before {
		l.from.t.Fatal("stale pairing must fail authentication before status collection")
	}
}

func TestMultiprocessStatus(t *testing.T) {
	directCases(t, func(t *testing.T, network string, ip netip.Addr) {
		bDir := t.TempDir()
		a := startChild(t, t.TempDir(), "A 主控", network, ip)
		b := startChild(t, bDir, "B 雪❄", network, ip)
		c := startChild(t, t.TempDir(), "C 星✨", network, ip)
		for _, n := range []*childNode{a, b, c} {
			if !n.info.Fresh {
				t.Fatal("reused child store")
			}
			for _, other := range []*childNode{a, b, c} {
				if n != other && (n.info.PID == other.info.PID || n.info.Status.NodeID == other.info.Status.NodeID ||
					n.info.Token == other.info.Token || n.cmd.Dir == other.cmd.Dir) {
					t.Fatal("children are not independent")
				}
			}
		}
		ab, ac := listenFor(a, b, network, ip), listenFor(a, c, network, ip)
		ba, ca := listenFor(b, a, network, ip), listenFor(c, a, network, ip)
		for _, l := range []processLink{ab, ac, ba, ca} {
			l.pair()
			l.check("probe")
		}

		// Both authenticated requests are in flight before either is
		// released. C's query spans B's cancellation, rotation and exit.
		ab.hold()
		ac.hold()
		ba.check("probe")
		ca.check("probe")
		if r := a.call(processCommand{Op: "cancel", Peer: b.info.Status.NodeID}); r.Outcome != "canceled" || r.Result != (Result{}) {
			t.Fatal("canceling an authenticated B query returned a status or wrong error")
		}
		b.call(processCommand{Op: "release"})
		ab.check("probe")
		key := b.call(processCommand{Op: "rotate"}).Token
		if !config.ValidSecret(key) || key == b.info.Token {
			t.Fatal("rotation did not replace B's key")
		}
		ab.rejectStale()
		b.stop()
		c.call(processCommand{Op: "release"})
		ac.check("finish")
		ac.check("probe")
		ca.check("probe")

		next := startChild(t, bDir, b.info.Status.Name, network, ip)
		if next.info.Fresh || next.info.Status.NodeID != b.info.Status.NodeID || next.info.Token != key {
			t.Fatal("B did not reopen the rotated identity")
		}
		// B also retained its pairing for A. A still holds the old key.
		ba.from = next
		ba.check("probe")
		ab = listenFor(a, next, network, ip)
		ab.rejectStale()
		ab.pair()
		ab.check("probe")
		ac.check("probe")
		ca.check("probe")
		next.stop()
		c.stop()
		a.stop()
	})
}
