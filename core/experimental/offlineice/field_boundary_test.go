//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestFieldScope(t *testing.T) {
	for _, line := range []string{
		"", "serve", "issue routed :10", "issue loopback 10.1.2.3:9000", "read routed [::1]:80",
		"read loopback 127.0.0.2:80", "read routed 0.0.0.0:1", "read routed example.invalid:40",
		"read routed [fe80::1%en0]:80", "read routed [2001:db8::1]:20", "read routed [::ffff:10.0.1.1]:30",
		"issue routed 10.1.2.3:0", "read routed 10.1.2.3:0042", "issue loopback 127.0.0.1:42 --binding [::1]:1001",
		"issue loopback [::1]:9001 --binding [::1]:9001", "issue loopback [::1]:9001 --fallback [::1]:9002",
	} {
		if _, err := parseField(strings.Fields(line)); err == nil {
			t.Fatal("invalid plan")
		}
	}
	f, err := parseField(strings.Fields("issue routed 10.2.0.1:41 --binding 10.2.0.2:42"))
	need(t, err)
	observed := netip.MustParseAddrPort("10.3.0.1:45")
	for _, line := range []string{
		"allow 10.3.0.1:45 127.0.0.1:46", "allow 10.3.0.1:45 10.2.0.2:42", "allow 10.3.0.1:45 10.2.0.1:41",
		"allow 10.3.0.1:45 10.3.0.1:46", "allow 10.3.0.1:45 192.0.2.3:40", "allow 10.3.0.1:44 10.2.0.3:43",
		"allow 10.3.0.1:45 [fd42::3]:1", "allow 10.3.0.1:45 10.2.0.3:43 ignored",
	} {
		if _, _, err := f.authorize(line, observed); err == nil {
			t.Fatal("unauthorized candidate")
		}
	}
	_, _, err = f.authorize("allow 10.3.0.1:45 10.2.0.3:43", observed)
	need(t, err)
	_, _, err = f.authorize("allow 10.3.0.1:45 10.2.0.3:43", addr{})
	if err == nil {
		t.Fatal("missing observation")
	}
}

func TestFieldEnvelope(t *testing.T) {
	b, a := fresh(t), fresh(t)
	bc, ac := fixtureCertificate(t, b), fixtureCertificate(t, a)
	p := approval{Self: b.id, Peer: a.id}
	q := approval{Self: a.id, Peer: b.id}
	sender, err := pinnedCards(p, bc, ac.Certificate[0])
	need(t, err)
	recipient, err := pinnedCards(q, ac, bc.Certificate[0])
	need(t, err)
	box, err := fieldKEM.GenerateKey()
	need(t, err)
	s := fieldKeys{cardIdentity: sender, public: box.PublicKey(), round: "one"}
	r := fieldKeys{cardIdentity: recipient, private: box, round: "one"}
	x := fieldCard{Until: time.Now().Add(30 * time.Second).Unix(), ICE: []byte("synthetic-ice-secret"), Invite: "synthetic-invite-secret"}
	raw, err := s.seal("offer", x)
	need(t, err)
	got, err := r.open("offer", raw)
	if err != nil || got.Invite != x.Invite || !bytes.Equal(got.ICE, x.ICE) || bytes.Contains(raw, []byte("secret")) {
		t.Fatal("protected offer")
	}
	if _, err = r.open("answer", raw); err == nil {
		t.Fatal("kind confusion")
	}
	r.round = "old"
	if _, err = r.open("offer", raw); err == nil {
		t.Fatal("cross round")
	}
	r.round = s.round
	s.cardIdentity = recipient
	forged, err := s.seal("offer", x)
	need(t, err)
	if _, err = r.open("offer", forged); err == nil {
		t.Fatal("unverified signature")
	}
}

func TestFieldInput(t *testing.T) {
	ctx := t.Context()
	for _, s := range []string{"offer AA==", "offer+ QQ==\n", "offer A=\n", "offer Q Q==\n", "answer QQ==\n", "offer " + strings.Repeat("A", 5000) + "\n"} {
		c := fieldIO{bufio.NewReaderSize(strings.NewReader(s), 1024), io.Discard, io.Discard}
		if _, err := c.read(ctx, "offer"); err == nil {
			t.Fatal("malformed record")
		}
	}
	in, out := io.Pipe()
	defer in.Close()
	defer out.Close()
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	c := fieldIO{bufio.NewReader(in), io.Discard, io.Discard}
	if _, err := c.read(ctx, "identity"); err != context.Canceled {
		t.Fatal("blocked handoff")
	}
}

func need(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
