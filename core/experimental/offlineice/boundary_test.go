//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func TestNoExchange(t *testing.T) {
	for _, mode := range []string{"unknown", "absent", "stale", "wrong_target"} {
		t.Run(mode, func(t *testing.T) {
			x := begin(t, [2]instance{fresh(t), fresh(t)}, mode, [2]addr{})
			b, a := x.ends[0], x.ends[1]
			switch mode {
			case "unknown":
				for i, c := range x.ends {
					p := x.plans[i]
					p.Remote = addr{}
					c.send(t, setup{Plan: p})
					c.read(t, errUnknownMapping.Error())
				}
			case "absent":
				b.send(t, setup{Plan: x.plans[0]})
				b.read(t, "card")
				a.send(t, setup{Plan: x.plans[1]})
				a.read(t, errMissingCard.Error())
				b.send(t, start{})
				b.read(t, errMissingCard.Error())
			default:
				x.signal(t)
				var old card
				if json.Unmarshal(x.answer, &old) != nil {
					t.Fatal("answer")
				}
				if mode == "stale" {
					old.Round = digest(x.answer)
				} else {
					old.Candidate = endpoint(x.gw.changed[1].LocalAddr())
				}
				b.send(t, start{Answer: encode(old), Budget: time.Second})
				b.read(t, errDenied.Error())
				// B did not authorize a start. The courier cancels A before checks.
				a.send(t, start{Abort: true, Budget: time.Second})
				a.read(t, errCancelled.Error())
			}
			for _, c := range x.ends {
				if s := c.finish(t, mode != "unknown"); s.Sent != 0 {
					t.Fatal("unauthorized send")
				}
			}
			x.gw.close()
			if x.gw.checks.Load()+x.gw.data.Load()+x.gw.bad.Load() != 0 {
				t.Fatal("preflight packet")
			}
			x.redaction(t, false)
			t.Logf("model=%s sent=0 closed=2 unauthorized=0", mode)
		})
	}
}

func TestCard(t *testing.T) {
	now := time.Now()
	p := approval{digest([]byte("b")), digest([]byte("a")), digest([]byte("round")), netip.AddrPortFrom(loop, 3001), netip.AddrPortFrom(loop, 3002), true, now.Add(30 * time.Second).Unix()}
	a := approval{p.Peer, p.Self, p.Round, p.Remote, p.Local, false, p.Until}
	offer := encode(p.outgoing(strings.Repeat("o", 16), strings.Repeat("s", 32), nil))
	answer := a.outgoing(strings.Repeat("a", 16), strings.Repeat("p", 32), offer)
	raw := encode(answer)
	if _, err := a.accept(offer, nil, now); err != nil {
		t.Fatal("valid offer")
	}
	if _, err := p.accept(raw, offer, now); err != nil {
		t.Fatal("valid answer")
	}
	for _, bad := range [][]byte{
		bytes.Repeat([]byte("x"), 1025), offer, append(bytes.Clone(raw), ' '),
		bytes.Replace(raw, []byte("{"), []byte("{\"Extra\":0,"), 1),
		bytes.Replace(raw, []byte("{"), []byte("{\"Kind\":\"answer-1\","), 1),
	} {
		if _, err := p.accept(bad, offer, now); err != errDenied {
			t.Fatal("ambiguous answer")
		}
	}
	for _, change := range []func(*card){
		func(c *card) { c.From = p.Self }, func(c *card) { c.To = p.Peer },
		func(c *card) { c.Kind = "offer-1" }, func(c *card) { c.Round = p.Self },
		func(c *card) { c.Until++ }, func(c *card) { c.Ufrag = "" }, func(c *card) { c.Password = "短" },
		func(c *card) { c.Candidate = p.Local }, func(c *card) { c.Target = p.Remote },
		func(c *card) { c.OfferHash = digest(raw) },
	} {
		bad := answer
		change(&bad)
		if _, err := p.accept(encode(bad), offer, now); err != errDenied {
			t.Fatal("altered answer")
		}
	}
	if _, err := p.accept(raw, offer, now.Add(time.Minute)); err != errDenied {
		t.Fatal("expiry")
	}
	if _, err := p.accept(raw, append(offer, ' '), now); err != errDenied {
		t.Fatal("different offer")
	}
	for _, ip := range []string{"0.0.0.0", "::1", "192.0.2.1", "10.0.0.1", "224.0.0.1", "::ffff:127.0.0.1"} {
		p.Remote = netip.AddrPortFrom(netip.MustParseAddr(ip), 3002)
		if p.valid(now) != errUnknownMapping {
			t.Fatal("unexpected address")
		}
	}
}

func TestDatagram(t *testing.T) {
	bind := func() *net.UDPConn {
		c, err := net.ListenUDP("udp4", udp(netip.AddrPortFrom(loop, 0)))
		if err != nil {
			t.Fatal("bind")
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	local, peer, trap := bind(), bind(), bind()
	target := endpoint(local.LocalAddr())
	s := &socket{PacketConn: local, bound: target, policy: approval{Local: target, Remote: endpoint(peer.LocalAddr()), Until: time.Now().Add(time.Minute).Unix()}}
	if _, err := s.WriteTo([]byte{0}, peer.LocalAddr()); !errors.Is(err, net.ErrClosed) {
		t.Fatal("before start")
	}
	s.active.Store(true)
	if _, err := s.WriteTo([]byte{0}, trap.LocalAddr()); err != errDenied {
		t.Fatal("wrong destination")
	}
	trap.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	if _, _, err := trap.ReadFrom(make([]byte, 10)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("trap contacted")
	}
	local.SetReadDeadline(time.Now().Add(time.Second))
	for _, b := range [][]byte{{1, 2, 3, 4, 5}, {7}} {
		if _, err := peer.WriteTo(b, local.LocalAddr()); err != nil {
			t.Fatal("fixture")
		}
	}
	buf := make([]byte, 4)
	n, from, err := s.ReadFrom(buf)
	if err != nil || n != 1 || buf[0] != 7 || endpoint(from) != s.policy.Remote || s.filtered.Load() != 1 {
		t.Fatal("truncated prefix")
	}
}
