//go:build octact_native && octact_ice_lab

package offlineice

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/node"
)

func runPeer(t *testing.T, m medium, ip netip.Addr, me, mode string) {
	i, other := 0, "a"
	if me == "a" {
		i, other = 1, "b"
	}
	v := fresh(t)
	cert := fixtureCertificate(t, v)
	c := labSocket(t, ip)
	bound := endpoint(c.LocalAddr())
	m.put(me+"-bound", bound)
	m.put(me+"-pin", v.id)
	m.put(me+"-leaf", cert.Certificate[0])
	var peer string
	var der []byte
	var permit reservation
	m.get(other+"-pin", &peer)
	m.get(other+"-leaf", &der)
	m.get("reservation", &permit)
	p := approval{v.id, peer, permit.Round, permit.Public[i], permit.Public[1-i], i == 0, permit.Until}
	if mode == "wrongpin" {
		der = cert.Certificate[0]
	}
	if mode == "unapproved" {
		p.Remote = addr{}
	}
	s := &socket{PacketConn: c, bound: bound, policy: p}
	defer s.Close()
	journal := audit.NewJournal(v.dir)
	record := func(action string, at time.Time, err error) {
		code := ""
		if err != nil {
			code, _, _ = strings.Cut(outcome(err), " ")
		}
		journal.Record(audit.DirectionOutbound, "cli", p.Peer, action, time.Since(at), code)
	}
	ctx, cancel := context.WithDeadline(t.Context(), time.Unix(p.Until, 0))
	defer cancel()
	at := time.Now()
	r, err := prepareStandard(ctx, s, standardBinding{mode != "disabled", permit.Front}, cert, der)
	record("ice_observe", at, err)
	x := &trial{secrets: []string{v.token}}
	// Reuse the P2 API assertions with only our own runtime and the peer pin.
	x.ends = [2]*child{{instance: v}, {instance: instance{id: peer}}}
	x.plans[0] = p
	wantObservation := map[string]error{
		"wrongpin": errDenied, "expired": errDenied, "wrongtx": errDenied, "mismatch": errDenied,
		"disabled": errUnknownMapping, "unapproved": errUnknownMapping,
		"timeout": errBlocked, "wrongsource": errBlocked,
	}
	if err != wantObservation[mode] {
		t.Fatal("unexpected observation outcome", outcome(err))
	}
	if err != nil {
		if s.Close() != nil {
			t.Fatal("close binding")
		}
	} else {
		m.sync(me, other, "-gathered")
		var offer, answer []byte
		at = time.Now()
		if !p.Offerer && mode != "absent" {
			m.take("offer", &offer)
		}
		raw, exchangeErr := r.exchange(offer)
		record("ice_exchange", at, exchangeErr)
		if p.Offerer {
			offer = raw
			if exchangeErr != nil {
				t.Fatal("issue offer")
			}
			if mode != "absent" {
				m.put("offer", offer)
				m.take("answer", &answer)
				if mode == "tampered" && len(answer) > 0 {
					answer[0] ^= 1
				}
			}
		} else if mode == "absent" {
			if exchangeErr != errMissingCard {
				t.Fatal("accepted missing offer")
			}
		} else {
			if exchangeErr != nil {
				t.Fatal("accept offer")
			}
			answer = raw
			if mode == "redirect" {
				// Even the pinned sender cannot nominate an unapproved port.
				var c card
				if json.Unmarshal(raw[ed25519.SignatureSize:], &c) != nil {
					t.Fatal("answer fixture")
				}
				c.Candidate = bound
				answer = r.standard.sign(encode(c))
			}
			m.put("answer", answer)
		}
		for _, wire := range [][]byte{offer, answer} {
			if len(wire) == 0 {
				continue
			}
			var body card
			if len(wire) <= ed25519.SignatureSize || json.Unmarshal(wire[ed25519.SignatureSize:], &body) != nil {
				t.Fatal("invalid fixture card")
			}
			x.secrets = append(x.secrets, body.Ufrag, body.Password)
		}
		cardErr := map[string]error{"absent": errMissingCard, "tampered": errDenied, "redirect": errDenied}[mode]
		// Verify both cards before either role starts. The answerer waits for
		// positive confirmation; a missing or rejected answer cannot start ICE.
		if p.Offerer {
			_, err = r.receive(answer, r.offer)
			m.put("accepted", err == nil)
			if err != cardErr {
				t.Fatal("answer preflight")
			}
		} else {
			var accepted bool
			m.get("accepted", &accepted)
			if accepted != (cardErr == nil) {
				t.Fatal("preflight")
			}
			answer = nil
		}
		if cardErr == nil || p.Offerer {
			budget, want := 3*time.Second, cardErr
			if mode == "dependent" || mode == "block" {
				budget, want = 350*time.Millisecond, errBlocked
			}
			check, stop := context.WithTimeout(ctx, budget)
			at = time.Now()
			pc, err := r.connect(check, answer)
			stop()
			record("ice_check", at, err)
			if errors.Is(err, context.DeadlineExceeded) {
				err = errBlocked
			}
			if err != want {
				t.Fatal("unexpected nomination", outcome(err))
			}
			if err == nil {
				x.standardStatus(t, ctx, m, me, other, mode, pc)
			}
		}
		if r.Close() != nil {
			t.Fatal("close path")
		}
	}
	if _, err := os.Stat(filepath.Join(v.dir, "runtime.json")); !os.IsNotExist(err) {
		t.Fatal("runtime record still present")
	}
	checkReleased(t, bound)
	stats := s.stats()
	success := mode == "standard" || mode == "drift"
	if mode == "wrongsource" && stats.Filtered != 1 || !stats.Closed || stats.Overlap+stats.Rejected != 0 || stats.Bound != (r != nil) ||
		stats.Probes != probeCount(mode)/2 || (stats.Sent > 0) != (success || mode == "dependent" || mode == "block") ||
		(stats.Data > 0) != success || (stats.Checks > 0) != success {
		t.Fatal("binding or packet evidence")
	}
	checkJournal(t, v.dir, x.secrets, success, r != nil, true)
	m.put(me+"-done", stats)
}

func (x *trial) standardStatus(t *testing.T, ctx context.Context, m medium, me, other, mode string, pc net.PacketConn) {
	local, p := x.ends[0], x.plans[0]
	e := node.New(host{}, local.dir, "ice-lab")
	if e.StartInviteICELab(ctx, pc, p.Local.String(), p.Remote.String(), p.Self, p.Peer) != nil {
		t.Fatal("start P2")
	}
	defer func() {
		done, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if e.Stop(done) != nil {
			t.Error("stop P2")
		}
		if _, err := pc.WriteTo([]byte{1}, udp(p.Remote)); !errors.Is(err, net.ErrClosed) {
			t.Error("retired path")
		}
	}()
	rt, err := localapi.Client(host{}, local.dir)
	if err != nil {
		t.Fatal("local API")
	}
	local.rt = rt
	x.secrets = append(x.secrets, rt.Token)
	m.sync(me, other, "-ready")
	for _, issuer := range []string{"b", "a"} {
		if me == issuer {
			m.put(me+"-invite", x.call(t, 0, "issue", "", ""))
			m.wait(other + "-granted")
		} else {
			x.call(t, 0, "status", "", "ERR_NOT_FOUND")
			var invitation string
			m.take(other+"-invite", &invitation)
			inv, err := config.ParseQUICInvite(invitation, p.Self, time.Now())
			if err != nil || inv.Issuer != p.Peer || inv.UDP != p.Remote.String() || inv.PeerUDP != p.Local.String() {
				t.Fatal("unexpected P2 invitation")
			}
			x.secrets = append(x.secrets, inv.Secret)
			x.call(t, 0, "redeem", invitation, "")
			x.call(t, 0, "status", "", "")
			x.call(t, 0, "redeem", invitation, "ERR_AUTH")
			m.put(me+"-granted", true)
		}
	}
	if mode == "drift" {
		if p.Offerer {
			m.put("drift", true)
		}
		m.wait("shifted")
		x.call(t, 0, "status", "", "ERR_NODE_UNREACHABLE")
	} else if p.Offerer {
		x.call(t, 0, "revoke", "", "")
		m.put("revoked", true)
		x.call(t, 0, "status", "", "")
	} else {
		m.wait("revoked")
		x.call(t, 0, "status", "", "ERR_AUTH")
	}
	m.sync(me, other, "-complete")
}
