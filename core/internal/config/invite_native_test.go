//go:build octact_native

package config

import (
	"bytes"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/ports"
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
		strings.Replace(code, "%3A", "%3a", 1), strings.Replace(code, "&exp=", "&exp=0", 1),
		strings.Replace(code, "&id=", "&id=00", 1), strings.Replace(code, i.Secret, "%", 1),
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
	reverse := Grant{ID: g.ID, InviteAddresses: g.InviteAddresses, Token: Secret()}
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
	p.Close()
	for _, invalid := range [][]byte{data[:len(data)/2], append(bytes.Clone(data), '{'),
		bytes.Replace(data, []byte(`"schema": 1`), []byte(`"schema": 2`), 1),
		bytes.Replace(data, []byte(`"inbound": {}`), []byte(`"inbound": null`), 1),
		bytes.Replace(data, []byte(`"schema": 1`), []byte(`"schema": 1, "extra": 2`), 1),
		bytes.Replace(data, []byte(s.Settings().NodeID), []byte(peer), 1), append([]byte(`{"schema":1,`), data[1:]...)} {
		if err = os.WriteFile(filepath.Join(s.dir, pairingFile), invalid, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = s.OpenPairings(); err != ErrInvalid {
			t.Fatal("accepted invalid state")
		}
	}
}

type lanPairFS struct {
	*testFS
	ports.LANOnly
}

type statusPairFS struct{ *testFS }

func (statusPairFS) StatusOnly() bool { return true }

func TestInviteRestrictedStore(t *testing.T) {
	for _, fs := range []Files{lanPairFS{testFS: new(testFS)}, statusPairFS{new(testFS)}} {
		s, err := Open(fs, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		if p, err := s.OpenPairings(); err != ErrInvalid || p != nil {
			t.Fatal("restricted store opened invitation state")
		}
		if p, err := s.OpenTCPPairings(); err != ErrInvalid || p != nil {
			t.Fatal("restricted store opened TCP invitation state")
		}
		if p, err := s.OpenQUICPairings(); err != ErrInvalid || p != nil {
			t.Fatal("restricted store opened QUIC invitation state")
		}
	}
}

func TestInviteStoreOwnership(t *testing.T) {
	s, p, _ := pairFixture(t)
	peer := NodeID([]byte("peer"))
	i, err := p.Issue(peer, localTCP)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := s.OpenPairings(); err != ErrInvalid || second != nil {
		t.Error("multiple writers opened the same pending invitation")
	}
	g, err := p.Exchange(i, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Remember(peer, Grant{ID: g.ID, InviteAddresses: g.InviteAddresses, Token: Secret()}); err != nil {
		t.Fatal(err)
	}
	p.Close()
	next, err := s.OpenPairings()
	if err != nil {
		t.Fatal(err)
	}
	p.Close() // A delayed close must not release the new writer.
	if _, err := s.OpenPairings(); err != ErrInvalid || !next.Accepts(peer, g) {
		t.Error("stale handle released the current writer")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenPairings(); err != ErrInvalid {
		t.Error("opened pairings without the instance lock")
	}
	if next.Accepts(peer, g) || next.Remove(peer, true) == nil {
		t.Error("authorization survived store close")
	}
	if got, ok := next.Outbound(peer); ok || got != (Grant{}) {
		t.Error("closed handle disclosed an outbound credential")
	}
	if _, err := next.Exchange(i, true); err != ErrInvite {
		t.Error("closed handle disclosed a receipt")
	}
}

func TestInviteRestartAndRevocation(t *testing.T) {
	s, p, fs := pairFixture(t)
	other, reverse, _ := pairFixture(t)
	issuer, peer := s.Settings().NodeID, other.Settings().NodeID
	restart := func() {
		t.Helper()
		dir := s.dir
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		var err error
		s, err = Open(fs, dir)
		if err != nil {
			t.Fatal(err)
		}
		p, err = s.OpenPairings()
		if err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	if _, err := other.AddCode(s.Settings().Code(localTCP), "旧码 📎"); err != nil {
		t.Fatal(err)
	}
	i, err := p.Issue(peer, localTCP)
	if err != nil {
		t.Fatal(err)
	}
	restart()
	g, err := p.Exchange(i, false)
	if err != nil || reverse.Remember(issuer, g) != nil {
		t.Fatal("pending invitation lost")
	}
	restart()
	if _, err := p.Exchange(i, false); err != ErrInvite {
		t.Fatal("second redemption after restart")
	}
	if got, err := p.Exchange(i, true); err != nil || got != g || !p.Accepts(peer, g) {
		t.Fatal("committed receipt lost")
	}
	if _, ok := p.Outbound(peer); ok || reverse.Accepts(issuer, g) ||
		p.Accepts(issuer, g) || s.AcceptsBearer("Bearer "+g.Token) {
		t.Fatal("grant crossed a direction, identity or bearer boundary")
	}
	back, err := reverse.Issue(issuer, "[::1]:9001")
	if err != nil {
		t.Fatal(err)
	}
	r, err := reverse.Exchange(back, false)
	if err != nil || p.Remember(peer, r) != nil {
		t.Fatal("independent reverse pairing failed")
	}
	if err := p.Remove(peer, true); err != nil {
		t.Fatal(err)
	}
	restart()
	if _, err := p.Exchange(i, true); err != ErrInvite || p.Accepts(peer, g) {
		t.Fatal("revoked grant or receipt restored")
	}
	h, ok := other.Find(issuer)
	if !ok || !s.AcceptsBearer("Bearer "+h.Token) || len(s.Hosts()) != 0 {
		t.Fatal("revocation changed legacy credentials")
	}
	i, err = p.Issue(peer, localTCP)
	if err != nil {
		t.Fatal(err)
	}
	g, err = p.Exchange(i, false)
	if err != nil {
		t.Fatal(err)
	}
	p.Close() // Reset through the shared store without an open pairing table.
	if err := s.Update(func(c *Settings) { c.Token = Secret() }); err != nil {
		t.Fatal(err)
	}
	restart()
	if _, err := p.Exchange(i, true); err != ErrInvite || p.Accepts(peer, g) || s.AcceptsBearer("Bearer "+h.Token) {
		t.Fatal("issuer reset failed to invalidate prior credentials")
	}
	if got, ok := p.Outbound(peer); !ok || got != r || !reverse.Accepts(issuer, got) {
		t.Fatal("issuer reset revoked the independent reverse grant")
	}
}

var errDirectorySync = errors.New("injected directory sync failure")

type pairingFaultFS struct {
	*testFS
	afterRename, unreadable bool
}

// Linux and Darwin replace the file before syncing its directory.
func (fs *pairingFaultFS) Replace(temp, target string) error {
	if err := fs.testFS.Replace(temp, target); err != nil {
		return err
	}
	if fs.afterRename && filepath.Base(target) == pairingFile {
		return errDirectorySync
	}
	return nil
}

func (fs *pairingFaultFS) CheckFile(path string) error {
	if fs.unreadable && filepath.Base(path) == pairingFile {
		return os.ErrPermission
	}
	return nil
}

func TestInviteReplaceFailure(t *testing.T) {
	for _, stage := range []string{"before-rename", "directory-sync", "unreadable"} {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			fs := &pairingFaultFS{testFS: new(testFS)}
			var s *Store
			restart := func() *Pairings {
				t.Helper()
				if s != nil {
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
				}
				var err error
				s, err = Open(fs, dir)
				if err != nil {
					t.Fatal(err)
				}
				p, err := s.OpenPairings()
				if err != nil {
					t.Fatal(err)
				}
				return p
			}
			defer func() {
				if s != nil {
					s.Close()
				}
			}()
			p := restart()
			peer := NodeID([]byte("peer"))
			i, err := p.Issue(peer, localTCP)
			if err != nil {
				t.Fatal(err)
			}
			reverse := Grant{ID: i.ID, InviteAddresses: InviteAddresses{TCP: "[::1]:9001"}, Token: Secret()}
			resume := func() {
				t.Helper()
				fs.fail, fs.afterRename, fs.unreadable = false, false, false
				if stage == "unreadable" {
					if p.Remember(peer, reverse) == nil {
						t.Fatal("stale handle wrote after failed reconciliation")
					}
					p = restart()
				}
			}
			inject := func() {
				fs.fail = stage == "before-rename"
				fs.afterRename = !fs.fail
				fs.unreadable = stage == "unreadable"
			}
			inject()
			if got, err := p.Exchange(i, false); err == nil || got != (Grant{}) ||
				fs.afterRename && (!errors.Is(err, errDirectorySync) || err.Error() != "ERR_OUTCOME_UNKNOWN") {
				t.Error("lost write failure or returned a grant")
			}
			resume()
			g, err := p.Exchange(i, true)
			if stage == "before-rename" {
				if err != ErrInvite {
					t.Fatal("pending invitation returned a receipt")
				}
				g, err = p.Exchange(i, false)
			}
			if err != nil || !p.Accepts(peer, g) {
				t.Error("visible grant missing")
			}
			if err := p.Remember(peer, reverse); err != nil {
				t.Fatal(err)
			}
			p = restart()
			if got, err := p.Exchange(i, true); err != nil || got != g {
				t.Error("unrelated write changed the receipt")
			}
			if _, err := p.Exchange(i, false); err != ErrInvite {
				t.Fatal("redeemed twice")
			}
			inject()
			if err := p.Remove(peer, true); err == nil || fs.afterRename && !errors.Is(err, errDirectorySync) ||
				p.Accepts(peer, g) != fs.fail {
				t.Error("lost revoke error or served stale authorization")
			}
			resume()
			if err := p.Remember(peer, reverse); err != nil {
				t.Fatal(err)
			}
			p = restart()
			if stage == "before-rename" {
				if !p.Accepts(peer, g) {
					t.Fatal("failed revoke changed the persisted grant")
				}
				return
			}
			if _, err := p.Exchange(i, true); err != ErrInvite || p.Accepts(peer, g) {
				t.Fatal("revocation lost after restart")
			}
		})
	}
}

func TestInviteTCPPair(t *testing.T) {
	for _, endpoints := range [][2]string{
		{"10.7.8.1:7680", "10.7.8.2:7680"},
		{"172.17.2.3:7680", "93.184.216.34:8443"},
		{"[fd10::1]:7680", "[fd10::2]:7680"},
		{"[2600::1]:7680", "[2600::2]:8443"},
		{"127.0.0.1:8000", "127.0.0.1:8001"},
		{"[::1]:8000", "[::1]:8001"},
	} {
		if _, _, ok := InvitePair(endpoints[0], endpoints[1]); !ok {
			t.Error("rejected numeric endpoints")
		}
	}
	for _, bad := range []string{"", "localhost:7680", "10.7.8.1:0", "10.7.8.1:07680", "0.0.0.0:7680",
		"10.7.8.2:7680", "10.7.8.2:8888", "127.0.0.1:7680", "169.254.1.1:7680", "198.18.1.1:7680",
		"192.0.2.1:7680", "100.64.0.1:7680", "224.0.0.1:7680", "255.255.255.255:7680", "[fd10::1]:7680",
		"[::ffff:10.7.8.1]:7680", "10.7.8.1:7680/extra"} {
		if _, _, ok := InvitePair(bad, "10.7.8.2:7680"); ok {
			t.Error("accepted invalid IPv4 endpoint")
		}
	}
	for _, bad := range []string{"[::]:7680", "[::1]:7680", "[ff02::1]:80", "[fe80::1]:7680",
		"[2001:db8::1]:7680", "[3fff::1]:7680", "[fd10::1%eth0]:7680", "[fd10:0::1]:7680"} {
		if _, _, ok := InvitePair("[fd10::2]:7680", bad); ok {
			t.Error("accepted invalid IPv6 endpoint")
		}
	}
}

func TestInviteTCPBindings(t *testing.T) {
	s, v1, _ := pairFixture(t)
	peer := NodeID([]byte("对端 🐙"))
	loop, err := v1.Issue(peer, localTCP)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenTCPPairings(); err != ErrInvalid {
		t.Fatal("simultaneous snapshots")
	}
	v1.Close()
	p, err := s.OpenTCPPairings()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	p.now = func() time.Time { return now }
	const issuerTCP, peerTCP = "[fd10::1]:8765", "[fd10::2]:6789"
	i, err := p.IssueAt(peer, InviteAddresses{TCP: issuerTCP, PeerTCP: peerTCP})
	if err != nil {
		t.Fatal(err)
	}
	if parsed, err := ParseTCPInvite(i.Code(), peer, now); err != nil || parsed != i {
		t.Fatal("pair round trip")
	}
	if _, err := ParseInvite(i.Code(), peer, now); err == nil {
		t.Fatal("downgrade to loopback")
	}
	if _, err := Parse(i.Code()); err == nil {
		t.Fatal("downgrade to connect")
	}
	for _, bad := range []string{loop.Code(), s.Settings().Code(localTCP), i.Code() + "&peer_tcp=x",
		strings.Replace(i.Code(), "v=2", "v=1", 1), strings.Replace(i.Code(), url.QueryEscape(peerTCP), "", 1)} {
		if _, err := ParseTCPInvite(bad, peer, now); err == nil {
			t.Fatal("invalid paired card")
		}
	}
	if _, err := ParseTCPInvite(i.Code(), peer, now.Add(inviteLife)); err == nil {
		t.Fatal("expired card")
	}
	for _, altered := range []string{"", "[fd10::2]:6790", "[fd10::3]:6789"} {
		bad := i
		bad.PeerTCP = altered
		if _, err := p.Exchange(bad, false); err != ErrInvite {
			t.Fatal("unbound redemption")
		}
	}
	g, err := p.Exchange(i, false)
	if err != nil || g.PeerTCP != peerTCP || !p.Accepts(peer, g) {
		t.Fatal("paired grant")
	}
	now = now.Add(inviteLife)
	if _, err := p.Exchange(i, true); err != ErrInvite || !p.Accepts(peer, g) {
		t.Fatal("expiry changed the grant or allowed receipt lookup")
	}
	if _, err := s.OpenPairings(); err != ErrInvalid {
		t.Fatal("loopback snapshot opened alongside TCP")
	}
	p.Close()
	v1, err = s.OpenPairings()
	if err != nil {
		t.Fatal(err)
	}
	if v1.Remember(peer, g) == nil || v1.Accepts(peer, g) {
		t.Fatal("cross-schema grant")
	}
	v1.Close()
	p, err = s.OpenTCPPairings()
	if err != nil || !p.Accepts(peer, g) {
		t.Fatal("paired grant lost on reopen")
	}
	bad := g
	bad.PeerTCP = "[fd10::2]:6790"
	if p.Accepts(peer, bad) {
		t.Fatal("unbound authorization")
	}
	if err := s.Update(func(v *Settings) { v.Token = Secret() }); err != nil {
		t.Fatal(err)
	}
	if p.Accepts(peer, g) {
		t.Fatal("issuer reset ignored")
	}
	p.Close()
	v1, err = s.OpenPairings()
	if err != nil {
		t.Fatal(err)
	}
	defer v1.Close()
	if _, err := v1.Exchange(loop, false); err != ErrInvite {
		t.Fatal("loopback reset ignored")
	}
}

func TestInviteQUICBindings(t *testing.T) {
	s, v1, _ := pairFixture(t)
	if _, err := s.OpenQUICPairings(); err != ErrInvalid {
		t.Fatal("simultaneous snapshots")
	}
	v1.Close()
	p, err := s.OpenQUICPairings()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenTCPPairings(); err != ErrInvalid {
		t.Fatal("TCP snapshot opened alongside QUIC")
	}
	peer := NodeID([]byte("对端 🐙"))
	pair := InviteAddresses{UDP: "[fd10::1]:8123", PeerUDP: "[fd10::2]:8124"}
	i, err := p.IssueAt(peer, pair)
	if err != nil {
		t.Fatal(err)
	}
	code, now := i.Code(), time.Now()
	if parsed, err := ParseQUICInvite(code, peer, now); err != nil || parsed != i {
		t.Fatal("QUIC round trip")
	}
	other := i
	other.InviteAddresses = InviteAddresses{TCP: pair.UDP, PeerTCP: pair.PeerUDP}
	if _, err := ParseTCPInvite(code, peer, now); err == nil {
		t.Fatal("accepted UDP card on TCP")
	}
	for _, bad := range []string{other.Code(), strings.Replace(code, "v=3", "v=2", 1), code + "&tcp=x", code + "&udp=x", strings.Replace(code, "peer_udp=", "peer_tcp=", 1)} {
		if _, err := ParseQUICInvite(bad, peer, now); err == nil {
			t.Fatal("accepted invalid card")
		}
	}
	if _, err := ParseQUICInvite(code, peer, now.Add(inviteLife)); err == nil {
		t.Fatal("expired")
	}
	for _, a := range []InviteAddresses{other.InviteAddresses, {UDP: pair.UDP, PeerUDP: "[fd10::2]:8125"}, {UDP: pair.UDP, PeerUDP: pair.PeerUDP, TCP: pair.UDP}} {
		bad := i
		bad.InviteAddresses = a
		if _, err := p.Exchange(bad, false); err != ErrInvite {
			t.Fatal("accepted changed pair")
		}
	}
	g, err := p.Exchange(i, false)
	if err != nil || !p.Accepts(peer, g) {
		t.Fatal("cross-transport grant")
	}
	p.Close()
	tcp, err := s.OpenTCPPairings()
	if err != nil || tcp.Remember(peer, g) == nil || tcp.Accepts(peer, g) {
		t.Fatal("TCP accepted QUIC grant")
	}
	tcp.Close()
	reopened, err := s.OpenQUICPairings()
	if err != nil || !reopened.Accepts(peer, g) {
		t.Fatal("lost grant")
	}
	if err := s.Update(func(v *Settings) { v.Token = Secret() }); err != nil || reopened.Accepts(peer, g) {
		t.Fatal("reset ignored")
	}
}
