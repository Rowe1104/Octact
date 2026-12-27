package runtime

import (
	"context"
	"strings"
	"testing"
	"time"

	"octact/core/internal/ipc"
	"octact/core/internal/policy"
	"octact/core/ports"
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

type earlyIndicator struct {
	ports.Host
	started, release chan struct{}
}

func (h earlyIndicator) StartIndicator(ctx context.Context, id string) (ports.IndicatorCreds, ports.NativeIndicatorVerifier, <-chan struct{}, error) {
	close(h.started)
	select {
	case <-h.release:
	case <-ctx.Done():
		return ports.IndicatorCreds{}, nil, nil, ctx.Err()
	}
	return ports.IndicatorCreds{Instance: id, PID: 42, ExpectedBinary: "test",
		Generation: 1, LaunchNonce: strings.Repeat("A", 43)}, h, ctx.Done(), nil
}

func (earlyIndicator) VerifyIndicatorPeer(ports.PeerIdentity, ports.IndicatorCreds) error {
	return ipc.ErrAuth
}

func TestEarlyIndicatorWaitsForRegistration(t *testing.T) {
	h := earlyIndicator{started: make(chan struct{}), release: make(chan struct{})}
	d := &daemon{ctx: t.Context(), instance: instance{
		id: strings.Repeat("a", 32), Config: Config{Host: h, ShowIndicator: true},
	}}
	go d.register()
	<-h.started
	result := make(chan *ipc.Gate, 1)
	go func() { result <- d.indicatorFor(42) }()
	select {
	case <-result:
		t.Fatal("early API peer classified before publication")
	case <-time.After(25 * time.Millisecond):
	}
	close(h.release)
	select {
	case gate := <-result:
		if gate == nil || gate != d.gate.Load() || gate.Ready() || d.indicatorFor(43) != nil || d.Indicator != nil {
			t.Fatal("incorrect gate, peer or premature readiness")
		}
	case <-time.After(time.Second):
		t.Fatal("registration did not release API peer")
	}
}

func TestIncomingAliasIsLocalAndDistinct(t *testing.T) {
	a, b := "first-private-fingerprint", "second-private-fingerprint"
	if incomingName(a, nil) == incomingName(b, nil) || incomingName(a, nil) == a || incomingName(a, map[string]string{a: "mine"}) != "mine" {
		t.Fatal("ambiguous peer")
	}
}
