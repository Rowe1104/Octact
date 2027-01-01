//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/pion/stun/v4"
)

func observationFixture(t *testing.T) (approval, observer, ed25519.PrivateKey) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal("fixture key")
	}
	p := approval{Self: digest([]byte("B")), Peer: digest([]byte("A")), Round: digest([]byte(rand.Text())), Offerer: true, Until: time.Now().Add(30 * time.Second).Unix()}
	return p, observer{Enabled: true, Front: netip.AddrPortFrom(loop, 3000), Key: pub}, key
}

func TestReceipt(t *testing.T) {
	p, o, key := observationFixture(t)
	tx := stun.NewTransactionID()
	id := stun.NewTransactionIDSetter(tx)
	src := netip.AddrPortFrom(loop, 3001)
	mapped := stun.XORMappedAddress{IP: src.Addr().AsSlice(), Port: int(src.Port())}
	sig := stun.RawAttribute{Type: receiptAttr, Value: ed25519.Sign(key, receipt(p, src, tx[:]))}
	raw := stun.MustBuild(stun.BindingSuccess, id, mapped, sig, stun.Fingerprint).Raw
	candidate, proof, err := o.parse(raw, tx, p)
	if err != nil || candidate != src {
		t.Fatal("valid observation")
	}
	corrupt := bytes.Clone(raw)
	corrupt[len(corrupt)-1] ^= 1
	for _, bad := range [][]byte{
		raw[:len(raw)-1], append(bytes.Clone(raw), 0), corrupt,
		stun.MustBuild(stun.BindingRequest, id, mapped, sig, stun.Fingerprint).Raw,
		stun.MustBuild(stun.BindingSuccess, id, mapped, mapped, sig, stun.Fingerprint).Raw,
		stun.MustBuild(stun.BindingSuccess, id, mapped, stun.Fingerprint).Raw,
		stun.MustBuild(stun.BindingSuccess, id, mapped, sig).Raw,
	} {
		if _, _, err := o.parse(bad, tx, p); err != errDenied {
			t.Fatal("invalid binding response accepted")
		}
	}
	tx[0] ^= 1
	if _, _, err := o.parse(raw, tx, p); err != errDenied {
		t.Fatal("wrong transaction")
	}
	p.Local, p.Remote = src, netip.AddrPortFrom(loop, 3002)
	offer := p.outgoing(strings.Repeat("u", 16), strings.Repeat("p", 32), nil)
	offer.observed(proof)
	a := approval{Self: p.Peer, Peer: p.Self, Round: p.Round, Until: p.Until, Local: p.Remote, Remote: src}
	if _, err := a.acceptFrom(encode(offer), nil, time.Now(), &o); err != nil {
		t.Fatal("valid reflected offer")
	}
	if _, err := a.acceptFrom(encode(offer), nil, time.Unix(a.Until, 0), &o); err != errDenied {
		t.Fatal("expired observation")
	}
	wrong := a
	wrong.Remote = netip.AddrPortFrom(loop, 3003)
	if _, err := wrong.acceptFrom(encode(offer), nil, time.Now(), &o); err != errDenied {
		t.Fatal("signed observation changed approved destination")
	}
	wrong.Remote = addr{}
	if _, err := wrong.acceptFrom(encode(offer), nil, time.Now(), &o); err != errUnknownMapping {
		t.Fatal("signed observation supplied missing approval")
	}
	for _, change := range []func(*approval){
		func(p *approval) { p.Self = p.Peer }, func(p *approval) { p.Peer = p.Self },
		func(p *approval) { p.Offerer = false }, func(p *approval) { p.Until++ }, func(p *approval) { p.Round = p.Peer },
	} {
		q := p
		change(&q)
		if o.verify(q, src, proof) {
			t.Fatal("receipt context mismatch")
		}
	}
	_, other, _ := observationFixture(t)
	if other.verify(p, src, proof) {
		t.Fatal("untrusted observer")
	}
}

func TestObservationScope(t *testing.T) {
	bind := func() *net.UDPConn {
		c, err := net.ListenUDP("udp4", udp(netip.AddrPortFrom(loop, 0)))
		if err != nil {
			t.Fatal("bind")
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	c, front, wrong := bind(), bind(), bind()
	p, o, _ := observationFixture(t)
	o.Front = endpoint(front.LocalAddr())
	s := &socket{PacketConn: c, bound: endpoint(c.LocalAddr()), policy: p}
	for _, v := range []string{"0.0.0.0:1", "127.0.0.1:0", "127.0.0.2:1", "192.0.2.1:1", "[::1]:1", "[::1%lo]:1", "[::ffff:127.0.0.1]:1"} {
		bad := o
		bad.Front = netip.MustParseAddrPort(v)
		if _, _, err := s.observe(t.Context(), bad); err != errDenied {
			t.Fatal("bad service scope")
		}
	}
	s.policy.Local = endpoint(wrong.LocalAddr())
	if _, _, err := s.observe(t.Context(), o); err != errDenied {
		t.Fatal("pre-filled local")
	}
	s.policy.Local, s.policy.Remote = addr{}, endpoint(wrong.LocalAddr())
	if _, _, err := s.observe(t.Context(), o); err != errDenied {
		t.Fatal("pre-filled remote")
	}
	s.policy.Remote = addr{}
	if s.probes.Load() != 0 {
		t.Fatal("unexpected probe")
	}
	if _, err := wrong.WriteTo([]byte{1}, c.LocalAddr()); err != nil {
		t.Fatal("foreign source fixture")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, _, err := s.observe(ctx, o); done <- err }()
	front.SetReadDeadline(time.Now().Add(time.Second))
	n, from, err := front.ReadFrom(make([]byte, 64))
	if err != nil || n != 28 || endpoint(from) != s.bound {
		t.Fatal("request source or size")
	}
	deadline := time.Now().Add(250 * time.Millisecond)
	for s.filtered.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if !errors.Is(<-done, context.Canceled) || s.filtered.Load() != 1 || s.reading.Load() ||
		s.probes.Load() != 1 || s.sent.Load() != 0 || s.boundOnce.Load() {
		t.Fatal("observer cancellation or foreign reply")
	}
	if _, _, err := s.observe(t.Context(), o); err != errDenied {
		t.Fatal("second probe")
	}
}
