//go:build octact_native && octact_ice_lab

package offlineice

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/protocol"
)

type trial struct {
	ends          [2]*child // B offers, A answers
	gw            *gateway
	plans         [2]approval
	offer, answer []byte
	secrets       []string
	source        *observer
}

func begin(t *testing.T, ids [2]instance, mode string, ports [2]addr) *trial {
	x := &trial{}
	if mode != "host" {
		// Reserve the original published ports before restarted children
		// acquire ephemeral bindings from the same kernel port pool.
		x.gw = mapped(t, mode, ports)
	}
	x.ends = [2]*child{spawn(t, ids[0], loop), spawn(t, ids[1], loop)}
	if mode == "host" {
		ports = [2]addr{x.ends[0].bound, x.ends[1].bound}
	} else {
		x.gw.forward(x.ends)
		ports = x.gw.public
	}
	roundID := digest([]byte(rand.Text()))
	until := time.Now().Add(30 * time.Second).Unix()
	for i, c := range x.ends {
		x.plans[i] = approval{c.id, ids[1-i].id, roundID, ports[i], ports[1-i], i == 0, until}
		x.secrets = append(x.secrets, c.token)
	}
	return x
}

func (x *trial) signal(t *testing.T) {
	b, a := x.ends[0], x.ends[1]
	if x.source != nil {
		x.gatherBoth(t)
		x.offer = b.read(t, "card").Card
		a.send(t, x.offer)
	} else {
		b.send(t, setup{Plan: x.plans[0]})
		x.offer = b.read(t, "card").Card
		a.send(t, setup{Plan: x.plans[1], Offer: x.offer})
	}
	x.answer = a.read(t, "card").Card
	for i, raw := range [][]byte{x.offer, x.answer} {
		var c card
		if json.Unmarshal(raw, &c) != nil {
			t.Fatal("invalid envelope")
		}
		x.secrets = append(x.secrets, c.Password, c.Ufrag)
		if x.source != nil {
			if c.Candidate != x.gw.public[i] || c.Candidate == x.ends[i].bound ||
				!x.source.verify(x.plans[i], c.Candidate, c.Proof) || c.Target != x.gw.public[1-i] {
				t.Fatal("candidate provenance")
			}
			x.secrets = append(x.secrets, c.Proof)
		}
	}
	if x.gw != nil && x.gw.checks.Load()+x.gw.data.Load() != 0 {
		t.Fatal("traffic before start")
	}
}

func (x *trial) connect(t *testing.T, mode string) {
	x.signal(t)
	budget, want := 3*time.Second, "ready"
	switch mode {
	case "block", "dependent":
		budget, want = 350*time.Millisecond, errBlocked.Error()
	case "cancel":
		want = errCancelled.Error()
	case "wrong_identity":
		want = errDenied.Error()
	}
	startAt := time.Now()
	cmd := start{Budget: budget, Cancel: mode == "cancel", WrongSelf: mode == "wrong_identity"}
	x.ends[1].send(t, cmd)
	cmd.Answer, cmd.DelayReceipt = x.answer, mode == "late"
	x.ends[0].send(t, cmd)
	for _, c := range x.ends {
		c.read(t, want)
		if want == "ready" {
			rt, err := localapi.Client(host{}, c.dir)
			if err != nil {
				t.Fatal("local api")
			}
			c.rt = rt
			x.secrets = append(x.secrets, rt.Token)
		}
	}
	if want != "ready" && mode != "wrong_identity" && time.Since(startAt) > 2*time.Second {
		t.Fatal("late failure")
	}
}

func (x *trial) call(t *testing.T, i int, op, card, want string) string {
	t.Helper()
	peer := x.ends[1-i].id
	arg := map[string]string{"peer": peer}
	if card != "" {
		arg = map[string]string{"card": card}
	}
	data, _ := json.Marshal(arg)
	budget := 3 * time.Second
	if want == "ERR_NODE_UNREACHABLE" {
		budget = 300 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(t.Context(), budget)
	defer cancel()
	raw, err := x.ends[i].rt.Call(ctx, "cli", "invite_"+op, data)
	if err != nil {
		if want == "" || err.Error() != want {
			t.Fatalf("unexpected %s failure, expected %q", op, want)
		}
		return ""
	}
	if want != "" {
		t.Fatalf("%s unexpectedly allowed", op)
	}
	switch op {
	case "recover":
		var receipt struct{ Peer, ID string }
		inv, err := config.ParseQUICInvite(card, x.ends[i].id, time.Now())
		if err != nil || json.Unmarshal(raw, &receipt) != nil || receipt.Peer != peer || receipt.ID != inv.ID {
			t.Fatal("receipt mismatch")
		}
	case "issue":
		var v struct{ Card string }
		if json.Unmarshal(raw, &v) != nil {
			t.Fatal("invitation")
		}
		inv, err := config.ParseQUICInvite(v.Card, peer, time.Now())
		local, remote := x.plans[i].Local, x.plans[i].Remote
		if x.source != nil {
			local, remote = x.gw.public[i], x.gw.public[1-i]
		}
		if err != nil || inv.Issuer != x.ends[i].id || inv.UDP != local.String() || inv.PeerUDP != remote.String() {
			t.Fatal("invite pair")
		}
		x.secrets = append(x.secrets, inv.Secret)
		return v.Card
	case "status":
		var st protocol.PeerStatus
		if json.Unmarshal(raw, &st) != nil || st.NodeID != peer || st.Name != "合成节点 🐙 + 50%" || st.CPUs < 1 || st.Version != "ice-lab" || st.Memory != 1024 || st.Free != 2048 || st.EasyTierEnabled || st.EasyTierConnected {
			t.Fatal("incomplete or incorrect status")
		}
	}
	return ""
}

func (x *trial) grant(t *testing.T, i int) string {
	card := x.call(t, i, "issue", "", "")
	x.call(t, 1-i, "redeem", card, "")
	x.call(t, 1-i, "status", "", "")
	return card
}

func (x *trial) redaction(t *testing.T, status bool) {
	x.checkAudit(t, status, true)
}

func (x *trial) checkAudit(t *testing.T, status, exchanged bool) {
	for _, c := range x.ends {
		store, err := config.Open(host{}, c.dir)
		if err != nil {
			t.Fatal("reopen")
		}
		pairs, err := store.OpenQUICPairings()
		if err != nil {
			t.Fatal("pairing table")
		}
		for _, other := range x.ends {
			if g, ok := pairs.Outbound(other.id); ok {
				x.secrets = append(x.secrets, g.Token)
			}
		}
		pairs.Close()
		store.Close()
	}
	for _, c := range x.ends {
		checkJournal(t, c.dir, x.secrets, status, exchanged, x.source != nil)
	}
}

func checkJournal(t *testing.T, dir string, secrets []string, status, exchanged, observed bool) {
	data, err := audit.NewJournal(dir).Export(audit.Filter{}, "jsonl")
	if err != nil || strings.Contains(data, "ice_exchange") != exchanged ||
		strings.Contains(data, "ice_observe") != observed || strings.Contains(data, "invite_status") != status {
		t.Fatal("audit missing")
	}
	for _, s := range append(secrets, "127.0.0.1", "::1", "octact://", "PRIVATE KEY", "合成节点", "\uFFFD") {
		if s == "" || strings.Contains(data, s) {
			t.Fatal("audit redaction")
		}
	}
}

func (x *trial) finish(t *testing.T, mode string) {
	success := mode != "block" && mode != "dependent" && mode != "cancel" && mode != "wrong_identity"
	if success || mode == "wrong_identity" {
		for _, c := range x.ends {
			c.send(t, true)
		}
	}
	var checks, data, sent, filtered, probes int64
	for _, c := range x.ends {
		s := c.finish(t, true)
		if s.Sent == 0 || success && (s.Checks == 0 || s.Data == 0) || !success && s.Data != 0 {
			t.Fatal("packet evidence")
		}
		if x.source != nil && s.Probes != 1 {
			t.Fatal("binding count")
		}
		probes += s.Probes
		checks += s.Checks
		data += s.Data
		sent += s.Sent
		filtered += s.Filtered
	}
	var shifted int64
	if g := x.gw; g != nil {
		g.close()
		shifted = g.shifted.Load()
		if g.bad.Load() != 0 || g.checks.Load() == 0 || success != (g.data.Load() > 0) {
			t.Fatal("gateway tuple")
		}
		if g.block && g.dropped.Load() == 0 || g.drift.Load() && (g.shifted.Load() == 0 || filtered == 0) {
			t.Fatal("missing fault evidence")
		}
	}
	x.redaction(t, success)
	if x.source != nil {
		x.gw.verifyObservation(t, 2)
		mode = family(x.ends[0].bound.Addr()) + "_" + mode
	}
	t.Logf("model=%s probes=%d sent=%d received_ice=%d received_data=%d filtered=%d shifted=%d closed=2 overlaps=0 unauthorized=0", mode, probes, sent, checks, data, filtered, shifted)
}

func TestOffline(t *testing.T) {
	for _, mode := range []string{"host", "mapped", "block", "dependent", "cancel", "wrong_identity", "drift", "restart"} {
		t.Run(mode, func(t *testing.T) {
			ids := [2]instance{fresh(t), fresh(t)}
			x := begin(t, ids, mode, [2]addr{})
			x.connect(t, mode)
			switch mode {
			case "block", "dependent", "cancel", "wrong_identity":
				x.finish(t, mode)
				return
			}
			x.call(t, 1, "status", "", "ERR_NOT_FOUND")
			card := x.grant(t, 0)
			x.call(t, 1, "redeem", card, "ERR_AUTH")
			x.call(t, 0, "status", "", "ERR_NOT_FOUND")
			switch mode {
			case "drift":
				x.gw.drift.Store(true)
				x.call(t, 1, "status", "", "ERR_NODE_UNREACHABLE")
				x.finish(t, mode)
				y := begin(t, ids, "rebind", [2]addr{})
				if y.gw.public == x.gw.public {
					t.Fatal("identical mapping")
				}
				y.connect(t, "rebind")
				y.call(t, 1, "status", "", "ERR_AUTH")
				y.grant(t, 0)
				y.finish(t, "rebind")
				return
			case "restart":
				x.grant(t, 1)
				x.call(t, 0, "revoke", "", "")
				x.finish(t, mode)
				y := begin(t, ids, "restart", x.gw.public)
				if _, err := y.plans[1].accept(x.offer, nil, time.Now()); err != errDenied {
					t.Fatal("previous offer accepted after restart")
				}
				y.connect(t, "restart")
				if _, err := y.plans[0].accept(x.answer, y.offer, time.Now()); err != errDenied {
					t.Fatal("previous answer accepted after restart")
				}
				if y.plans[0].Round == x.plans[0].Round {
					t.Fatal("round reused")
				}
				y.call(t, 1, "redeem", card, "ERR_AUTH")
				y.call(t, 1, "status", "", "ERR_AUTH")
				y.call(t, 0, "status", "", "")
				y.finish(t, "restarted")
				return
			}
			x.grant(t, 1)
			x.call(t, 0, "revoke", "", "")
			x.call(t, 1, "status", "", "ERR_AUTH")
			x.call(t, 0, "status", "", "")
			x.finish(t, mode)
		})
	}
}

func TestLateReceipt(t *testing.T) {
	x := begin(t, [2]instance{fresh(t), fresh(t)}, "late", [2]addr{})
	x.connect(t, "late")
	b, a := x.ends[0], x.ends[1]
	card := x.call(t, 0, "issue", "", "")
	data, _ := json.Marshal(map[string]string{"card": card})
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := a.rt.Call(ctx, "cli", "invite_redeem", data)
		done <- err
	}()
	b.read(t, "renamed")
	cancel()
	if err := <-done; err == nil || err.Error() != "ERR_OUTCOME_UNKNOWN" {
		t.Fatal("lost receipt misreported")
	}
	// Wait until the outbound handler has also abandoned the request.
	// Do not probe by retrying redemption or racing recovery with it.
	j := audit.NewJournal(a.dir)
	limit := time.Now().Add(2 * time.Second)
	for {
		events, err := j.Query(audit.Filter{Action: "invite_redeem", Direction: audit.DirectionOutbound})
		if err != nil || len(events) > 1 || time.Now().After(limit) {
			t.Fatal("outbound redemption audit")
		}
		if len(events) == 1 {
			if events[0].ErrorCode != "ERR_OUTCOME_UNKNOWN" {
				t.Fatal("unexpected outbound outcome")
			}
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	b.send(t, true)
	x.call(t, 1, "status", "", "ERR_NOT_FOUND")
	x.call(t, 1, "recover", card, "")
	x.call(t, 1, "status", "", "")
	x.call(t, 0, "revoke", "", "")
	x.call(t, 1, "status", "", "ERR_AUTH")
	x.finish(t, "late")
	for _, action := range []string{"invite_redeem", "invite_recover"} {
		events, err := audit.NewJournal(b.dir).Query(audit.Filter{Action: action, Direction: audit.DirectionInbound})
		if err != nil || len(events) != 1 {
			t.Fatal("expected one redemption and one recovery")
		}
	}
}
