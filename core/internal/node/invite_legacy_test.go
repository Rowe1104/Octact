//go:build !octact_native

package node

import (
	"os"
	"path/filepath"
	"testing"

	"octact/core/internal/protocol"
)

func TestInviteAbsentInDefaultBuild(t *testing.T) {
	e, rt, _ := launch(t)
	if e.invites != nil || len(protocol.InviteMethods()) != 0 {
		t.Fatal("native invitation surface in default runtime")
	}
	if _, err := rt.Call(t.Context(), "cli", "invite_issue", nil); err == nil || err.Error() != "ERR_UNKNOWN_METHOD" {
		t.Fatal("unexpected default runtime response", err)
	}
	if err := New(fixture{}, t.TempDir(), "test").StartInviteTCP(t.Context(), "127.0.0.1:7681", "127.0.0.1:7682", e.store.Settings().NodeID); err != protocol.ErrParams {
		t.Fatal("explicit invitations available in default build")
	}
	if err := New(fixture{}, t.TempDir(), "test").StartInviteQUIC(t.Context(), "127.0.0.1:7681", "127.0.0.1:7682", e.store.Settings().NodeID); err != protocol.ErrParams {
		t.Fatal("QUIC invitations available in default build")
	}
	for _, name := range []string{"pairings-v1.json", "pairings-v2.json", "pairings-v3.json"} {
		if _, err := os.Stat(filepath.Join(e.dir, name)); !os.IsNotExist(err) {
			t.Fatal("default runtime created a native snapshot")
		}
	}
}
