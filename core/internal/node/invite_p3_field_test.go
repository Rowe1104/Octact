//go:build octact_native && octact_ice_lab

package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"octact/core/internal/localapi"
	"octact/core/internal/protocol"
	"octact/core/internal/transport"
)

func TestFieldLocalScope(t *testing.T) {
	for _, issuer := range []bool{false, true} {
		a, pc := reserveQUIC(t)
		b, _ := reserveQUIC(t)
		pair, err := transport.NewInviteUDP(a.addr, b.addr)
		if err != nil {
			t.Fatal(err)
		}
		e := New(fixture{}, a.dir, "test")
		if err = e.StartFieldStatus(t.Context(), pc, pair, strings.Repeat("a", 64), b.id, issuer, time.Now().Add(time.Minute), nil, nil); err != protocol.ErrAuth {
			t.Fatal("wrong local pin")
		}
		e = New(fixture{}, a.dir, "test")
		if err = e.StartFieldStatus(t.Context(), pc, pair, a.id, b.id, issuer, time.Now().Add(time.Minute), nil, nil); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if e.Stop(ctx) != nil {
				t.Error("shutdown")
			}
		})
		rt, err := localapi.Client(fixture{}, a.dir)
		if err != nil {
			t.Fatal(err)
		}
		blocked := []string{"invite_issue", "reset_token", "shutdown", "host_status", "audit_export", "exec", "fs_transfer", "mcp"}
		if issuer {
			blocked = append(blocked, "invite_redeem", "invite_recover", "invite_forget")
		} else {
			blocked = append(blocked, "invite_revoke")
		}
		for _, op := range blocked {
			if _, err = rt.Call(t.Context(), "cli", op, []byte("{}")); err == nil || err.Error() != protocol.ErrUnavailable.Error() {
				t.Fatalf("unexpected %s result: %v", op, err)
			}
		}
	}
}
