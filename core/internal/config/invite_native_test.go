//go:build octact_native

package config

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const localTCP = "127.0.0.1:9876"

func pairFixture(t *testing.T) (*Store, *Pairings, *testFS) {
	t.Helper()
	fs := new(testFS)
	s, err := Open(fs, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	p, err := s.OpenPairings()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return s, p, fs
}

func TestInviteStrictCard(t *testing.T) {
	s, p, _ := pairFixture(t)
	now := time.Now()
	p.now = func() time.Time { return now }
	peer := NodeID([]byte("主控 📎"))
	i, err := p.Issue(peer, "[::1]:9001")
	if err != nil {
		t.Fatal(err)
	}
	code := i.Code()
	cfg := s.Settings()
	if got, err := ParseInvite(code, peer, now); err != nil || got != i ||
		strings.Contains(code, cfg.Token) || strings.Contains(code, cfg.MeshSecret) {
		t.Fatal("card round trip")
	}
	if _, err := Parse(code); err == nil {
		t.Fatal("v1 invitation became a legacy Host")
	}
	reject := func(code, peer string, at time.Time) {
		t.Helper()
		if _, err := ParseInvite(code, peer, at); err != ErrInvite {
			t.Fatal("unexpected invitation acceptance or error")
		}
	}
	reject(cfg.Code(localTCP), peer, now)
	reject(code, cfg.NodeID, now)
	reject(code, NodeID([]byte("other")), now)
	reject(code, peer, now.Add(inviteLife))
	reject(code, peer, now.Add(-time.Second))
	for _, bad := range []string{"", "octact://invite?", code + "#", code + "&tok=" + Secret(), code + "&v=1",
		code + "&peer=" + peer, code + "&", code + "\n", code + strings.Repeat("x", 1024),
		strings.Replace(code, "v=1", "v=2", 1), strings.Replace(code, "peer-to-issuer-status", "reverse", 1),
		strings.Replace(code, cfg.NodeID, "", 1), strings.Replace(code, i.Secret, "%ff", 1),
		strings.Replace(code, strconv.FormatInt(i.Expires, 10), "0", 1)} {
		reject(bad, peer, now)
	}
	for _, addr := range []string{"localhost:80", "127.0.0.1:0", "[::ffff:127.0.0.1]:90", "[::1%lo]:90",
		"192.0.2.1:80", "0.0.0.0:80", "[::]:80", "127.0.0.1:090", "127.0.0.1:80/a"} {
		reject(strings.Replace(code, url.QueryEscape(i.TCP), url.QueryEscape(addr), 1), peer, now)
	}
}

func TestInviteSingleUse(t *testing.T) {
	s, p, fs := pairFixture(t)
	now := time.Now()
	p.now = func() time.Time { return now }
	peer := NodeID([]byte("peer"))
	i, err := p.Issue(peer, localTCP)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exchange(i, true); err != ErrInvite {
		t.Fatal("receipt consumed an invitation")
	}
	fs.fail = true
	if _, err = p.Exchange(i, false); err != ErrInvalid {
		t.Fatal("failed commit reported success")
	}
	fs.fail = false
	for _, change := range []func(*Invite){
		func(c *Invite) { c.Peer = NodeID([]byte("wrong")) },
		func(c *Invite) { c.Issuer = peer },
		func(c *Invite) { c.Secret = s.Settings().Token },
		func(c *Invite) { c.ID = "" },
		func(c *Invite) { c.TCP = "127.0.0.1:9002" },
		func(c *Invite) { c.Expires++ },
	} {
		bad := i
		change(&bad)
		if _, err := p.Exchange(bad, false); err != ErrInvite {
			t.Fatal("wrong binding accepted")
		}
	}
	var wg sync.WaitGroup
	var wins atomic.Int32
	var winner Grant
	for range 32 {
		wg.Go(func() {
			g, err := p.Exchange(i, false)
			if err == nil {
				if wins.Add(1) == 1 {
					winner = g
				}
			} else if err != ErrInvite {
				t.Error("unexpected exchange error")
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 || !p.Accepts(peer, winner) {
		t.Fatal("expected exactly one valid grant")
	}
	g, err := p.Exchange(i, true)
	if err != nil || g != winner || g.Token == s.Settings().Token || g.Token == i.Secret {
		t.Fatal("receipt changed the grant")
	}
	data, err := s.read(pairingFile)
	if err != nil || bytes.Contains(data, []byte(i.Secret)) || bytes.Contains(data, []byte(s.Settings().Token)) {
		t.Fatal("secret persisted in clear")
	}
	fs.fail = true
	if p.Remove(peer, true) == nil || !p.Accepts(peer, g) {
		t.Fatal("failed revoke changed state")
	}
	fs.fail = false
	other, err := p.Issue(NodeID([]byte("other")), localTCP)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(inviteLife)
	if _, err := p.Exchange(other, false); err != ErrInvite {
		t.Fatal("expired redemption")
	}
	if _, err := p.Exchange(i, true); err != ErrInvite || !p.Accepts(peer, g) {
		t.Fatal("receipt and grant lifetimes confused")
	}
	t.Log("32 concurrent exchanges, one committed grant, expired invite and recovery denied")
}

func TestInviteSnapshot(t *testing.T) {
	s, p, _ := pairFixture(t)
	peer := NodeID([]byte("peer"))
	i, err := p.Issue(peer, localTCP)
	if err != nil {
		t.Fatal(err)
	}
	g, err := p.Exchange(i, false)
	if err != nil {
		t.Fatal(err)
	}
	reverse := Grant{ID: g.ID, TCP: g.TCP, Token: Secret()}
	if err = p.Remember(peer, reverse); err != nil {
		t.Fatal(err)
	}
	reopen := func() {
		t.Helper()
		p.Close()
		if err := p.Remove(peer, true); err == nil {
			t.Fatal("closed writer")
		}
		p, err = s.OpenPairings()
		if err != nil {
			t.Fatal(err)
		}
	}
	reopen()
	if _, err = p.Exchange(i, false); err != ErrInvite || !p.Accepts(peer, g) {
		t.Fatal("reopened grant was lost or reusable")
	}
	next, err := p.Issue(peer, localTCP)
	if err != nil || next.ID == i.ID || p.Accepts(peer, g) {
		t.Fatal("failed to rotate")
	}
	if _, err = p.Exchange(i, true); err != ErrInvite {
		t.Fatal("rotated receipt revived")
	}
	if err = s.Update(func(settings *Settings) { settings.Token = Secret() }); err != nil {
		t.Fatal(err)
	}
	reopen()
	if _, err = p.Exchange(next, false); err != ErrInvite {
		t.Fatal("issuer reset resurrected invite")
	}
	if kept, ok := p.Outbound(peer); !ok || kept != reverse {
		t.Fatal("reverse grant lost")
	}
	if err = p.Remove(peer, false); err != nil {
		t.Fatal(err)
	}
	reopen()
	if _, ok := p.Outbound(peer); ok {
		t.Fatal("forgotten grant restored")
	}
	data, err := s.read(pairingFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range [][]byte{data[:len(data)/2], bytes.Replace(data, []byte(`"schema": 1`), []byte(`"schema": 2`), 1),
		bytes.Replace(data, []byte(s.Settings().NodeID), []byte(peer), 1), append([]byte(`{"schema":1,`), data[1:]...)} {
		if err = os.WriteFile(filepath.Join(s.dir, pairingFile), invalid, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = s.OpenPairings(); err != ErrInvalid {
			t.Fatal("accepted invalid state")
		}
	}
}
