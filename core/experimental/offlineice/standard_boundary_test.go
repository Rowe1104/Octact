//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/pion/stun/v4"

	"octact/core/internal/config"
)

func TestStandardBinding(t *testing.T) {
	p, signed, key := observationFixture(t)
	tx := stun.NewTransactionID()
	id := stun.NewTransactionIDSetter(tx)
	for _, ip := range []netip.Addr{loop, netip.IPv6Loopback()} {
		a := netip.AddrPortFrom(ip, 3001)
		mapped := stun.XORMappedAddress{IP: ip.AsSlice(), Port: int(a.Port())}
		raw := stun.MustBuild(stun.BindingSuccess, id, mapped).Raw
		fp := stun.MustBuild(stun.BindingSuccess, id, mapped, stun.Fingerprint).Raw
		for _, wire := range [][]byte{raw, fp} {
			if got, proof, err := parseStandard(wire, tx, p); err != nil || got != a || proof != "" {
				t.Fatal("standard response")
			}
			if _, _, err := signed.parse(wire, tx, p); err != errDenied {
				t.Fatal("signed mode accepted unsigned observation")
			}
		}
		corrupt := bytes.Clone(fp)
		corrupt[len(fp)-1] ^= 1
		receipt := stun.RawAttribute{Type: receiptAttr, Value: ed25519.Sign(key, receipt(p, a, tx[:]))}
		for _, bad := range [][]byte{
			raw[:len(raw)-1], append(bytes.Clone(raw), 0), corrupt,
			stun.MustBuild(stun.BindingRequest, id, mapped).Raw,
			stun.MustBuild(stun.BindingSuccess, stun.TransactionID, mapped).Raw,
			stun.MustBuild(stun.BindingSuccess, id, mapped, mapped).Raw,
			stun.MustBuild(stun.BindingSuccess, id, mapped, receipt, stun.Fingerprint).Raw,
			stun.MustBuild(stun.BindingSuccess, id, stun.XORMappedAddress{IP: ip.AsSlice()}).Raw,
		} {
			if _, _, err := parseStandard(bad, tx, p); err != errDenied {
				t.Fatal("invalid response or mode crossover")
			}
		}
	}
}

func fixtureCertificate(t *testing.T, v instance) tls.Certificate {
	t.Helper()
	s, err := config.Open(host{}, v.dir)
	if err != nil {
		t.Fatal("identity")
	}
	cert := s.Certificate()
	if s.Close() != nil {
		t.Fatal("close identity")
	}
	return cert
}

func TestStandardCards(t *testing.T) {
	b, a := fresh(t), fresh(t)
	bc, ac := fixtureCertificate(t, b), fixtureCertificate(t, a)
	p, _, _ := observationFixture(t)
	p.Self, p.Peer = b.id, a.id
	p.Local, p.Remote = netip.AddrPortFrom(loop, 3001), netip.AddrPortFrom(loop, 3002)
	q := approval{p.Peer, p.Self, p.Round, p.Remote, p.Local, false, p.Until}
	sender, err := pinnedCards(p, bc, ac.Certificate[0])
	if err != nil {
		t.Fatal("offer identity")
	}
	receiver, err := pinnedCards(q, ac, bc.Certificate[0])
	if err != nil {
		t.Fatal("answer identity")
	}
	for _, pair := range []struct {
		own  tls.Certificate
		peer []byte
	}{
		{ac, ac.Certificate[0]}, {bc, bc.Certificate[0]}, {bc, nil},
		{tls.Certificate{Certificate: bc.Certificate, PrivateKey: ac.PrivateKey}, ac.Certificate[0]},
	} {
		if _, err := pinnedCards(p, pair.own, pair.peer); err != errDenied {
			t.Fatal("pin mismatch")
		}
	}
	u, pwd := strings.Repeat("u", 16), strings.Repeat("p", 32)
	body := p.outgoing(u, pwd, nil)
	offer := sender.sign(encode(body))
	if _, err := receiver.accept(q, offer, nil, time.Now()); err != nil {
		t.Fatal("signed offer")
	}
	answer := receiver.sign(encode(q.outgoing(u, pwd, offer)))
	if _, err := sender.accept(p, answer, offer, time.Now()); err != nil {
		t.Fatal("signed answer")
	}
	if _, err := sender.accept(p, answer, offer[1:], time.Now()); err != errDenied {
		t.Fatal("offer hash")
	}
	if _, err := receiver.accept(q, offer, nil, time.Unix(q.Until, 0)); err != errDenied {
		t.Fatal("expired")
	}
	bad := bytes.Clone(offer)
	bad[0] ^= 1
	for _, raw := range [][]byte{bad, offer[:64], encode(body), receiver.sign(encode(body)), append(bytes.Clone(offer), 0), bytes.Repeat([]byte("a"), 1089)} {
		if _, err := receiver.accept(q, raw, nil, time.Now()); err != errDenied {
			t.Fatal("signature or format")
		}
	}
	for _, change := range []func(*card){
		func(c *card) { c.Round = p.Self }, func(c *card) { c.To = p.Self },
		func(c *card) { c.Candidate = netip.AddrPortFrom(loop, 3003) },
		func(c *card) { c.observed("foreign") },
	} {
		wrong := body
		change(&wrong)
		if _, err := receiver.accept(q, sender.sign(encode(wrong)), nil, time.Now()); err != errDenied {
			t.Fatal("signed but not approved")
		}
	}
}

func TestStandardScope(t *testing.T) {
	b, a := fresh(t), fresh(t)
	bc, ac := fixtureCertificate(t, b), fixtureCertificate(t, a)
	bind := func() addr { return endpoint(labSocket(t, loop).LocalAddr()) }
	c := labSocket(t, loop)
	p, _, _ := observationFixture(t)
	p.Self, p.Peer, p.Local, p.Remote = b.id, a.id, bind(), bind()
	s := &socket{PacketConn: c, bound: endpoint(c.LocalAddr()), policy: p}
	front := bind()
	for _, bad := range []addr{s.bound, p.Local, p.Remote, {}, netip.MustParseAddrPort("[::1]:3001"), netip.MustParseAddrPort("127.0.0.2:3001")} {
		if _, err := prepareStandard(t.Context(), s, standardBinding{true, bad}, bc, ac.Certificate[0]); err != errDenied {
			t.Fatal("ambiguous or out-of-scope service")
		}
	}
	for _, bad := range []addr{s.bound, p.Local, front} {
		s.policy.Remote = bad
		if _, err := prepareStandard(t.Context(), s, standardBinding{true, front}, bc, ac.Certificate[0]); err == nil {
			t.Fatal("ambiguous peer")
		}
	}
	s.policy = p
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, err := prepareStandard(ctx, s, standardBinding{true, front}, bc, ac.Certificate[0]); err != context.Canceled {
		t.Fatal("cancelled observation")
	}
	if s.probes.Load()+s.sent.Load() != 0 || s.boundOnce.Load() {
		t.Fatal("unexpected traffic or handoff")
	}
}

func TestPrivateMedium(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("private medium requires POSIX mode bits")
	}
	for _, mode := range []string{"directory", "collision", "permissions", "oversize", "ambiguous"} {
		t.Run(mode, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "private")
			if os.Mkdir(dir, 0700) != nil {
				t.Fatal("create fixture")
			}
			want := "unsafe private record"
			var err error
			switch mode {
			case "directory":
				err = os.Chmod(dir, 0755)
				want = "fresh private directory required"
			case "collision":
				err = os.WriteFile(filepath.Join(dir, "server"), nil, 0600)
				want = "publish private record"
			case "permissions":
				path := filepath.Join(dir, "sources")
				if os.WriteFile(path, nil, 0600) != nil {
					t.Fatal("fixture")
				}
				err = os.Chmod(path, 0644)
			case "oversize":
				err = os.WriteFile(filepath.Join(dir, "sources"), make([]byte, 4097), 0600)
			case "ambiguous":
				err = os.WriteFile(filepath.Join(dir, "sources"), []byte("[] "), 0600)
				want = "ambiguous private record"
			}
			if err != nil {
				t.Fatal("private fixture")
			}
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestStandardRole$")
			cmd.Env = append(os.Environ(), "OCTACT_STUN_ROLE=binding", "OCTACT_STUN_FAMILY=udp4", "OCTACT_STUN_CASE=standard", "OCTACT_STUN_DIR="+dir)
			out, err := cmd.Output()
			if err == nil || !bytes.Contains(out, []byte(want)) {
				t.Fatal("unsafe medium not refused as expected")
			}
			if _, err := os.Lstat(filepath.Join(dir, "server.new")); !os.IsNotExist(err) {
				t.Fatal("temporary record retained")
			}
		})
	}
}
