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
	failSync, failRead atomic.Bool
}

func (h *inviteFaultHost) Replace(temp, target string) error {
	if err := os.Rename(temp, target); err != nil {
		return err
	}
	if filepath.Base(target) == "pairings-v1.json" && h.failSync.Swap(false) {
		return errors.New("private directory sync detail")
	}
	return nil
}

func (h *inviteFaultHost) CheckFile(path string) error {
	if filepath.Base(path) == "pairings-v1.json" && h.failRead.Load() {
		return os.ErrPermission
	}
	return nil
}

func restartInviteNode(t *testing.T, e *Engine) (*Engine, localapi.Runtime) {
	t.Helper()
	addr, id := e.addr, e.store.Settings().NodeID
	if err := e.store.Update(func(c *config.Settings) { c.ListenAddr = addr }); err != nil {
		t.Fatal(err)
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
	if err := next.Start(t.Context()); err != nil {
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
	ha, hb := new(inviteFaultHost), new(inviteFaultHost)
	a, ra, _ := launchWithHost(t, ha)
	b, rb, _ := launchWithHost(t, hb)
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
	if _, err := rb.Call(t.Context(), "cli", "reset_token", nil); err != nil {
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
