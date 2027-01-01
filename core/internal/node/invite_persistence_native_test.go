//go:build octact_native

package node

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/localapi"
)

// Simulate a directory sync failure after the snapshot became visible.
type inviteFaultHost struct {
	fixture
	file                          string
	failSync, failRead, failReset atomic.Bool
}

func (h *inviteFaultHost) Replace(temp, target string) error {
	if err := os.Rename(temp, target); err != nil {
		return err
	}
	name := filepath.Base(target)
	if (name == h.file && h.failSync.Swap(false)) || (name == "config.json" && h.failReset.Swap(false)) {
		return errors.New("private directory sync detail")
	}
	return nil
}

func (h *inviteFaultHost) CheckFile(path string) error {
	if filepath.Base(path) == h.file && h.failRead.Load() {
		return os.ErrPermission
	}
	return nil
}

func restartInviteNode(t *testing.T, e *Engine) (*Engine, localapi.Runtime) {
	t.Helper()
	addr, id := e.addr, e.store.Settings().NodeID
	if e.endpoint == nil {
		if err := e.store.Update(func(c *config.Settings) { c.ListenAddr = addr }); err != nil {
			t.Fatal(err)
		}
	}
	old := e.invites.(*invitations)
	if err := e.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.OpenPairings(); err == nil || old.Remove(config.NodeID([]byte("peer")), true) == nil {
		t.Fatal("retired store or pairing handle still writable")
	}
	if _, err := os.Stat(filepath.Join(e.dir, "runtime.json")); !os.IsNotExist(err) {
		t.Fatal("runtime record not removed")
	}
	next := New(e.native, e.dir, "restart")
	var err error
	if ep := e.endpoint; ep != nil {
		start := next.StartInviteTCP
		if ep.dialQUIC != nil {
			start = next.StartInviteQUIC
		}
		err = start(t.Context(), addr, ep.path.Remote(), ep.peer)
	} else {
		err = next.Start(t.Context())
	}
	if err != nil {
		t.Fatal("restart failed")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := next.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	rt, err := localapi.Client(next.native, next.dir)
	if err != nil || next.addr != addr || next.store.Settings().NodeID != id {
		t.Fatal("identity changed")
	}
	return next, rt
}

func TestInviteNodePersistence(t *testing.T) {
	t.Run("loopback", func(t *testing.T) { testInvitePersistence(t, "loopback") })
	t.Run("tcp", func(t *testing.T) { testInvitePersistence(t, "tcp") })
	t.Run("quic", func(t *testing.T) { testInvitePersistence(t, "quic") })
}

func testInvitePersistence(t *testing.T, mode string) {
	ha, hb := &inviteFaultHost{file: "pairings-v1.json"}, &inviteFaultHost{file: "pairings-v1.json"}
	var a, b *Engine
	var ra, rb localapi.Runtime
	switch mode {
	case "quic":
		ha.file, hb.file = "pairings-v3.json", "pairings-v3.json"
		x, lx := reserveQUIC(t)
		y, ly := reserveQUIC(t)
		lx.Close()
		a, ra = x.startQUICWithHost(t, y, ha)
		ly.Close()
		b, rb = y.startQUICWithHost(t, x, hb)
	case "tcp":
		ha.file, hb.file = "pairings-v2.json", "pairings-v2.json"
		x, lx := reserveInvite(t)
		y, ly := reserveInvite(t)
		lx.Close()
		a, ra = x.startWithHost(t, y, ha)
		ly.Close()
		b, rb = y.startWithHost(t, x, hb)
	default:
		a, ra, _ = launchWithHost(t, ha)
		b, rb, _ = launchWithHost(t, hb)
	}
	aid, bid := a.store.Settings().NodeID, b.store.Settings().NodeID
	if _, err := b.store.OpenPairings(); err == nil {
		t.Fatal("second snapshot opened")
	}
	const unknown = "ERR_OUTCOME_UNKNOWN"
	hb.failSync.Store(true)
	inviteCall(t, rb, "invite_issue", aid, unknown)
	inviteCall(t, rb, "invite_revoke", aid, "")
	card := inviteCall(t, rb, "invite_issue", aid, "")
	b, rb = restartInviteNode(t, b)
	hb.failSync.Store(true)
	inviteCall(t, ra, "invite_redeem", card, unknown)
	inviteCall(t, ra, "invite_status", bid, "ERR_NOT_FOUND")
	// An unrelated outbound write must preserve the consumed invitation.
	reverse := inviteCall(t, ra, "invite_issue", bid, "")
	inviteCall(t, rb, "invite_redeem", reverse, "")
	b, rb = restartInviteNode(t, b)
	ha.failSync.Store(true)
	inviteCall(t, ra, "invite_recover", card, unknown)
	inviteCall(t, ra, "invite_status", bid, "")
	a, ra = restartInviteNode(t, a)
	inviteCall(t, ra, "invite_status", bid, "")
	inviteCall(t, rb, "invite_status", aid, "")
	ha.failSync.Store(true)
	inviteCall(t, ra, "invite_forget", bid, unknown)
	inviteCall(t, ra, "invite_status", bid, "ERR_NOT_FOUND")
	inviteCall(t, ra, "invite_recover", card, "")

	for _, unreadable := range []bool{false, true} {
		hb.failSync.Store(true)
		hb.failRead.Store(unreadable)
		inviteCall(t, rb, "invite_revoke", aid, unknown)
		hb.failRead.Store(false)
		inviteCall(t, ra, "invite_status", bid, "ERR_AUTH")
		if unreadable {
			inviteCall(t, rb, "invite_forget", aid, "ERR_IO")
		} else {
			inviteCall(t, rb, "invite_recover", reverse, "")
		}
		b, rb = restartInviteNode(t, b)
		inviteCall(t, ra, "invite_status", bid, "ERR_AUTH")
		inviteCall(t, ra, "invite_recover", card, "ERR_AUTH")
		inviteCall(t, rb, "invite_status", aid, "")
		card = inviteCall(t, rb, "invite_issue", aid, "")
		inviteCall(t, ra, "invite_redeem", card, "")
	}
	if mode != "loopback" {
		hb.failReset.Store(true)
		if _, err := rb.Call(t.Context(), "cli", "reset_token", nil); err == nil || err.Error() != unknown {
			t.Error("uncertain reset not reported")
		}
		inviteCall(t, ra, "invite_status", bid, "ERR_AUTH")
		inviteCall(t, rb, "invite_recover", reverse, "ERR_IO")
	} else if _, err := rb.Call(t.Context(), "cli", "reset_token", nil); err != nil {
		t.Fatal(err)
	}
	b, rb = restartInviteNode(t, b)
	inviteCall(t, ra, "invite_status", bid, "ERR_AUTH")
	inviteCall(t, rb, "invite_status", aid, "")
	for _, e := range []*Engine{a, b} {
		log, err := e.log.Export(audit.Filter{}, "jsonl")
		if err != nil || !strings.Contains(log, unknown) || strings.Contains(log, "private directory") {
			t.Fatal("missing uncertain outcome or leaked filesystem detail")
		}
	}
}
