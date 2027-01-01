//go:build octact_native && octact_ice_lab

package offlineice

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/pion/stun/v4"
)

// The gateway translates probes from the two exact child bindings. The
// observer sees only packets from its two gateway ports and derives each
// XOR-MAPPED-ADDRESS from ReadFrom, never from the courier's setup.
func (g *gateway) serve(t *testing.T, x *trial, mode string) *observer {
	key, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal("observer key")
	}
	front, server := endpoint(g.front.LocalAddr()), endpoint(g.server.LocalAddr())
	plans := x.plans
	listen := func(c *net.UDPConn, allowed [2]addr, handle func(int, addr, *stun.Message) error) {
		g.wg.Go(func() {
			var buf [65536]byte
			var seen [2]bool
			for {
				n, src, err := c.ReadFromUDPAddrPort(buf[:])
				if err != nil {
					return
				}
				i := 0
				if src != allowed[0] {
					i = 1
				}
				m := &stun.Message{Raw: buf[:n]}
				if src != allowed[i] || seen[i] || n != 28 || m.Decode() != nil || m.Type != stun.BindingRequest ||
					len(m.Attributes) != 1 || stun.Fingerprint.Check(m) != nil {
					g.bad.Add(1)
					continue
				}
				seen[i] = true
				if handle(i, src, m) != nil {
					g.bad.Add(1)
				}
			}
		})
	}
	listen(g.front, [2]addr{x.ends[0].bound, x.ends[1].bound}, func(i int, _ addr, req *stun.Message) error {
		g.arrivals.Add(1)
		_, err := g.ports[i].WriteToUDPAddrPort(req.Raw, server)
		return err
	})
	listen(g.server, g.public, func(i int, src addr, req *stun.Message) error {
		g.bindings.Add(1)
		if mode == "timeout" {
			return nil
		}
		sig := ed25519.Sign(private, receipt(plans[i], src, req.TransactionID[:]))
		if mode == "badproof" {
			sig[0] ^= 1
		}
		mapped := stun.XORMappedAddress{IP: src.Addr().AsSlice(), Port: int(src.Port())}
		reply, err := stun.Build(stun.BindingSuccess, req, mapped, stun.RawAttribute{Type: receiptAttr, Value: sig}, stun.Fingerprint)
		if err != nil {
			return err
		}
		_, err = g.server.WriteToUDPAddrPort(reply.Raw, src)
		return err
	})
	return &observer{Enabled: mode != "disabled", Front: front, Key: key}
}

func (g *gateway) verifyObservation(t *testing.T, want int64) {
	t.Helper()
	if g.arrivals.Load() != want || g.bindings.Load() != want || g.bad.Load() != 0 {
		t.Fatal("binding evidence")
	}
	for _, c := range []*net.UDPConn{g.front, g.server, g.ports[0], g.ports[1], g.changed[0], g.changed[1]} {
		if c != nil {
			checkReleased(t, endpoint(c.LocalAddr()))
		}
	}
}

func checkReleased(t *testing.T, a addr) {
	t.Helper()
	probe, err := net.ListenUDP(family(a.Addr()), udp(a))
	if err != nil {
		t.Fatal("fixture port held")
	}
	probe.Close()
}

func observedTrial(t *testing.T, ip netip.Addr, mode string) *trial {
	x := &trial{gw: mappedIP(t, mode, [2]addr{}, ip, true)}
	for i := range x.ends {
		x.ends[i] = spawn(t, fresh(t), ip)
		x.secrets = append(x.secrets, x.ends[i].token)
	}
	roundID := digest([]byte(rand.Text()))
	until := time.Now().Add(30 * time.Second).Unix()
	if mode == "expired" {
		until = time.Now().Unix()
	}
	for i, c := range x.ends {
		x.plans[i] = approval{Self: c.id, Peer: x.ends[1-i].id, Round: roundID, Offerer: i == 0, Until: until}
	}
	x.gw.forward(x.ends)
	x.source = x.gw.serve(t, x, mode)
	return x
}

func (x *trial) gatherBoth(t *testing.T) {
	for i, c := range x.ends {
		p := x.plans[i]
		if p.Local != (addr{}) || p.Remote != (addr{}) {
			t.Fatal("pre-filled mapping")
		}
		c.send(t, setup{Plan: p, Observe: x.source})
	}
	for _, c := range x.ends {
		c.read(t, "observed")
	}
	for i, c := range x.ends {
		c.send(t, [2]addr{x.gw.public[i], x.gw.public[1-i]})
		c.read(t, "gathered")
	}
	if x.gw.bindings.Load() != 2 {
		t.Fatal("expected both observations before exchange")
	}
	x.ends[0].send(t, []byte(nil))
}

func TestObserver(t *testing.T) {
	for _, ip := range []netip.Addr{loop, netip.IPv6Loopback()} {
		for _, mode := range []string{"observed", "dependent", "drift", "disabled", "timeout", "expired", "absent", "tampered", "badproof"} {
			t.Run(family(ip)+"/"+mode, func(t *testing.T) {
				x := observedTrial(t, ip, mode)
				switch mode {
				case "observed", "dependent", "drift":
					x.connect(t, mode)
					if mode != "dependent" {
						x.call(t, 1, "status", "", "ERR_NOT_FOUND")
						invitation := x.grant(t, 0)
						x.call(t, 1, "redeem", invitation, "ERR_AUTH")
						x.call(t, 0, "status", "", "ERR_NOT_FOUND")
						x.grant(t, 1)
						if mode == "drift" {
							x.gw.drift.Store(true)
							x.call(t, 1, "status", "", "ERR_NODE_UNREACHABLE")
						} else {
							x.call(t, 0, "revoke", "", "")
							x.call(t, 1, "status", "", "ERR_AUTH")
							x.call(t, 0, "status", "", "")
						}
					}
					x.finish(t, mode)
				default:
					x.noPath(t, mode)
				}
			})
		}
	}
}

func (x *trial) noPath(t *testing.T, mode string) {
	b, a := x.ends[0], x.ends[1]
	var probes int64
	prepared := mode == "absent" || mode == "tampered"
	var stats [2]result
	switch mode {
	case "absent":
		x.gatherBoth(t)
		a.send(t, []byte(nil))
		raw := b.read(t, "card").Card
		var offer card
		if json.Unmarshal(raw, &offer) != nil {
			t.Fatal("offer")
		}
		x.secrets = append(x.secrets, offer.Password, offer.Ufrag, offer.Proof)
		a.read(t, errMissingCard.Error())
		b.send(t, start{Budget: time.Second})
		b.read(t, errMissingCard.Error())
		probes = 2
	case "tampered":
		x.signal(t)
		var reply card
		if json.Unmarshal(x.answer, &reply) != nil {
			t.Fatal("answer")
		}
		reply.Candidate = endpoint(x.gw.changed[1].LocalAddr())
		b.send(t, start{Answer: encode(reply), Budget: time.Second})
		b.read(t, errDenied.Error())
		a.send(t, start{Abort: true, Budget: time.Second})
		a.read(t, errCancelled.Error())
		probes = 2
	default:
		want := errDenied
		if mode == "disabled" {
			want = errUnknownMapping
		}
		if mode == "badproof" {
			probes = 2
		}
		if mode == "timeout" {
			want = errBlocked
			probes = 2
		}
		at := time.Now()
		for i, c := range x.ends {
			c.send(t, setup{Plan: x.plans[i], Observe: x.source})
		}
		for i, c := range x.ends {
			stats[i] = c.read(t, want.Error()).Stats
		}
		if time.Since(at) > 2*time.Second {
			t.Fatal("late discovery failure")
		}
	}
	for i, c := range x.ends {
		s := c.finish(t, prepared)
		if !prepared {
			s = stats[i]
		}
		if !s.Closed || s.Bound != prepared || s.Probes != probes/2 || s.Sent+s.Checks+s.Data+s.Rejected+s.Overlap != 0 {
			t.Fatal("unexpected traffic or ownership")
		}
	}
	g := x.gw
	g.close()
	g.verifyObservation(t, probes)
	if g.checks.Load()+g.data.Load() != 0 {
		t.Fatal("unexpected peer traffic")
	}
	x.checkAudit(t, false, prepared)
	t.Logf("model=%s_%s probes=%d sent=0 closed=2 overlaps=0 unauthorized=0", family(b.bound.Addr()), mode, probes)
}
