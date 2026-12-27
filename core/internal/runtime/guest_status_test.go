package runtime

import (
	"context"
	"octact/core/internal/policy"
	"testing"
	"testing/synctest"
	"time"
)

func TestGuestStatusOverlap(t *testing.T) {
	for _, mode := range []string{"success", "cancel", "revoke"} {
		t.Run(mode, func(t *testing.T) {
			grant, revoke := context.WithCancel(t.Context())
			defer revoke()
			waiter, cancel := context.WithCancel(grant)
			defer cancel()
			var g statusGroup
			entered, release := make(chan struct{}), make(chan struct{})
			type answer struct {
				data object
				err  error
			}
			first, second := make(chan answer, 1), make(chan answer, 1)
			go func() {
				v, e := g.read(grant, grant, func() (object, error) { close(entered); <-release; return object{"ok": true}, nil })
				first <- answer{v, e}
			}()
			<-entered
			go func() {
				v, e := g.read(waiter, grant, func() (object, error) { return nil, conflict })
				second <- answer{v, e}
			}()
			until := time.Now().Add(time.Second)
			for g.merged.Load() == 0 && time.Now().Before(until) {
				time.Sleep(time.Millisecond)
			}
			if mode == "cancel" {
				cancel()
			}
			if mode == "revoke" {
				revoke()
			}
			close(release)
			a, b := <-first, <-second
			if g.merged.Load() != 1 {
				t.Fatal("duplicate request")
			}
			if mode == "revoke" {
				if a.err != policy.ErrRevoked || b.err == nil || a.data != nil || b.data != nil {
					t.Fatal("stale response")
				}
				return
			}
			if a.err != nil || a.data["ok"] != true {
				t.Fatal("leader")
			}
			if mode == "cancel" && b.err != context.Canceled || mode == "success" && (b.err != nil || b.data["ok"] != true) {
				t.Fatal("waiter", b.err)
			}
			if _, err := g.read(grant, grant, func() (object, error) { return nil, conflict }); err != conflict {
				t.Fatal("cached result")
			}
		})
	}
}

func TestGuestLeaderCancellationAndIsolation(t *testing.T) {
	for _, cancelFirst := range []bool{true, false} {
		var group statusGroup
		leader, cancel := context.WithCancel(t.Context())
		started, release := make(chan struct{}), make(chan struct{})
		type reply struct {
			result object
			err    error
		}
		primary, other := make(chan reply, 1), make(chan reply, 1)
		go func() {
			out, err := group.read(leader, t.Context(), func() (object, error) {
				close(started)
				<-release
				return object{"displays": []any{object{"name": "first"}}}, leader.Err()
			})
			primary <- reply{out, err}
		}()
		<-started
		go func() {
			out, err := group.read(t.Context(), t.Context(), func() (object, error) {
				return object{"displays": []any{object{"name": "second"}}}, nil
			})
			other <- reply{out, err}
		}()
		until := time.Now().Add(2 * time.Second)
		for group.merged.Load() == 0 && time.Now().Before(until) {
			time.Sleep(time.Millisecond)
		}
		if cancelFirst {
			cancel()
		}
		close(release)
		a, b := <-primary, <-other
		cancel()
		if group.merged.Load() != 1 || b.err != nil {
			t.Fatal("lost waiter", b.err)
		}
		get := func(r reply) object { return r.result["displays"].([]any)[0].(object) }
		if cancelFirst {
			if a.err != context.Canceled || get(b)["name"] != "second" {
				t.Fatal("cancelled leader leaked")
			}
		} else {
			if a.err != nil {
				t.Fatal(a.err)
			}
			get(a)["name"] = "changed"
			if get(b)["name"] != "first" {
				t.Fatal("shared nested result")
			}
		}
	}
	params := object{"payload": object{}}
	req := object{"method": "node.status", "params": params}
	if !shareableStatus(req) {
		t.Fatal("plain status")
	}
	params["request_id"] = "separate"
	if shareableStatus(req) {
		t.Fatal("combined operation with request id")
	}
}

func TestApprovalNotice(t *testing.T) {
	var a Applications
	d := new(daemon)
	d.Applications = &a
	timing := new(approvalTiming)
	d.view.Store(&snapshot{ctx: t.Context(), sharing: &share{timing: timing}})
	d.ApplicationReady("current")
	if !a.wait(t.Context()) {
		t.Fatal("lost wake before subscription")
	}
	a.mark("previous", true)
	if timing.decision.Load() != 0 {
		t.Fatal("stale id")
	}
	a.mark("current", false)
	a.mark("current", true)
	if timing.shown.Load() == 0 || timing.decision.Load() == 0 {
		t.Fatal("missing stages")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if a.wait(ctx) {
		t.Fatal("cancelled subscription")
	}
}

func TestPairFailureExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := new(daemon)
		d.rememberPair(object{"phase": "tls"})
		time.Sleep(time.Minute)
		d.rememberPair(object{"phase": "reply"})
		time.Sleep(31 * time.Second)
		if f := d.lastPair.Load(); f == nil || f.info["phase"] != "reply" {
			t.Fatal("old expiry removed new failure")
		}
		time.Sleep(time.Minute)
		if d.lastPair.Load() != nil {
			t.Fatal("stale pairing failure")
		}
		d.rememberPair(object{"phase": "dial"})
		_, c, e := d.beginNetwork(t.Context(), "joining")
		if e != nil || d.lastPair.Load() != nil {
			t.Fatal("new attempt retained failure")
		}
		d.endNetwork(c)
	})
}
