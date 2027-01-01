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
	if _, err := os.Stat(filepath.Join(e.dir, "pairings-v1.json")); !os.IsNotExist(err) {
		t.Fatal("default runtime created a native snapshot")
	}
}
