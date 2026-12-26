package runtime

import (
	"testing"

	"octact/core/internal/policy"
)

func TestRestrictedDesktopCannotAttachOrManageInbound(t *testing.T) {
	c := &Client{instance: instance{Config: Config{OutboundOnly: true}}}
	w := Workbench{Client: c}
	d := daemon{instance: c.instance}
	for _, tt := range []struct {
		op, verb string
		args     object
	}{
		{"requestServe", "serve", object{"enabled": true}},
		{"requestInvite", "invite", object{}},
		{"requestResume", "resume", object{}},
		{"requestGrant", "grant", object{}},
		{"requestApprove", "approve", object{}},
		{"requestPolicy", "policy", object{"action": "apply"}},
	} {
		if _, e := w.Execute(t.Context(), tt.op, tt.args); e != unavailable {
			t.Errorf("%s returned %v", tt.op, e)
		}
		if tt.verb != "policy" && d.permitted(tt.verb, tt.args) != unavailable {
			t.Errorf("admin accepted %s", tt.verb)
		}
	}
	for _, mode := range []string{"restricted", "desktop", "unregistered"} {
		for _, ready := range []bool{true, false} {
			for _, listening := range []bool{true, false} {
				r := object{"mode": mode, "listening": listening, "status": object{"indicator_ready": ready}}
				if c.Compatible(r) != (mode == "restricted" && !ready && !listening) {
					t.Fatal("mode mismatch", r)
				}
			}
		}
	}
	// Restoring a saved enabled policy must not grant readiness. Even
	// a subsequent explicit registration attempt cannot arm this instance.
	addr := "127.0.0.1:7680"
	raw, e := policy.Edit([]byte(initialPolicy), &addr, "")
	if e != nil || d.pol.Apply(raw) != nil || !d.pol.Inspect().Enabled {
		t.Fatal("setup")
	}
	d.register()
	if d.indicatorReady() || d.listener.Load() != nil {
		t.Fatal("armed without bar")
	}
}
func TestIncomingAliasIsLocalAndDistinct(t *testing.T) {
	a, b := "first-private-fingerprint", "second-private-fingerprint"
	if incomingName(a, nil) == incomingName(b, nil) || incomingName(a, nil) == a || incomingName(a, map[string]string{a: "mine"}) != "mine" {
		t.Fatal("ambiguous peer")
	}
}
