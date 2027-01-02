//go:build octact_native && octact_ice_lab

package offlineice

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"

	"octact/core/internal/audit"
)

// Local decisions arrive on the private pipe, never in a peer card.
type checkPlan struct {
	PeerLeaf              []byte
	Consent, DropRequests bool
}

type checkReport struct {
	result
	Dropped, UseCandidate int64
	Nominated             bool
}

// Keep the actual kernel tuples. Only ICE Binding traffic may cross the
// socket, even after nomination. Count drops at the receiving endpoint.
type checkWire struct {
	net.PacketConn
	plan                         approval
	drop                         bool
	denied, dropped, nominations atomic.Int64
}

func (w *checkWire) bindingPacket(b []byte, controlling bool) (ok, nominate bool) {
	m := stun.Message{Raw: b}
	if !stun.IsMessage(b) || m.Decode() != nil || int(m.Length)+20 != len(b) {
		return false, false
	}
	if m.Type == stun.BindingSuccess {
		return !w.drop, false // In the loss control neither end may reply.
	}
	use := m.Contains(stun.AttrUseCandidate)
	return m.Type == stun.BindingRequest && m.Contains(stun.AttrICEControlling) == controlling &&
		m.Contains(stun.AttrICEControlled) != controlling && (!use || controlling), use
}

func (w *checkWire) WriteTo(b []byte, to net.Addr) (int, error) {
	ok, nominate := w.bindingPacket(b, w.plan.Offerer)
	if !ok || endpoint(to) != w.plan.Remote || w.plan.Remote.Addr() != loop {
		w.denied.Add(1)
		return 0, errDenied
	}
	n, err := w.PacketConn.WriteTo(b, to)
	if err == nil && nominate {
		w.nominations.Add(1)
	}
	return n, err
}

func (w *checkWire) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, from, err := w.PacketConn.ReadFrom(b)
		if err != nil {
			return 0, nil, err
		}
		if ok, _ := w.bindingPacket(b[:n], !w.plan.Offerer); !ok || endpoint(from) != w.plan.Remote {
			w.denied.Add(1)
			return 0, nil, errDenied
		}
		if !w.drop {
			return n, from, nil
		}
		w.dropped.Add(1)
	}
}

// This entry consumes the ICE result in the child. No adapter, invitation
// or node runtime is handed to the caller.
func checkOnly(t *testing.T, ctx context.Context, conn *net.UDPConn, cert tls.Certificate, req setup, in *json.Decoder, out *json.Encoder) (report checkReport, err error) {
	p, plan := req.Plan, req.Check
	wire := &checkWire{PacketConn: conn, plan: p, drop: plan.DropRequests}
	s := &socket{PacketConn: wire, bound: endpoint(conn.LocalAddr()), policy: p}
	defer func() {
		need(t, s.Close())
		report.result = s.stats()
		report.Dropped = wire.dropped.Load()
		report.UseCandidate = wire.nominations.Load()
		if wire.denied.Load() != 0 {
			t.Fatal("unexpected Binding traffic")
		}
	}()
	if !plan.Consent || req.Observe != nil || p.Local != s.bound || p.Local.Addr() != loop {
		return report, errDenied
	}
	if err = p.valid(time.Now()); err != nil {
		return report, err
	}
	id, err := pinnedCards(p, cert, plan.PeerLeaf)
	if err != nil {
		return report, err
	}
	r, err := gather(ctx, s, nil, "")
	if err != nil {
		return report, err
	}
	defer func() { need(t, r.Close()) }()
	r.standard = id
	raw, err := r.exchange(req.Offer)
	if err != nil {
		return report, err
	}
	need(t, out.Encode(event{Stage: "card", Card: raw}))
	// The answerer waits for the offerer's receipt of this exact signed
	// answer, which already commits to the complete signed offer.
	var answer []byte
	if p.Offerer {
		need(t, in.Decode(&answer))
		if _, err = r.receive(answer, raw); err != nil {
			return report, err
		}
		sig := ed25519.Sign(id.key, signatureInput([]byte(digest(answer))))
		need(t, out.Encode(event{Stage: "receipt", Card: sig}))
	} else {
		var receipt []byte
		need(t, in.Decode(&receipt))
		if !ed25519.Verify(id.peer, signatureInput([]byte(digest(raw))), receipt) {
			return report, errDenied
		}
	}
	budget := 3 * time.Second
	if plan.DropRequests {
		budget = 350 * time.Millisecond
	}
	check, stop := context.WithTimeout(ctx, budget)
	defer stop()
	if _, err = r.connect(check, answer); err != nil {
		return report, err
	}
	selected, ok := r.agent.GetSelectedCandidatePairStats()
	if !ok || selected.PacketsSent != 0 || selected.PacketsReceived != 0 {
		t.Fatal("selection or application traffic")
	}
	report.Nominated = selected.Nominated
	need(t, out.Encode(event{Stage: selected.State.String()}))
	var closePath bool
	need(t, in.Decode(&closePath))
	if !closePath {
		return report, errDenied
	}
	return report, nil
}

func TestSignedChecksOnly(t *testing.T) {
	for _, mode := range []string{"direct", "no_reply", "same_endpoint", "self", "wrong_pin", "expired", "declined", "non_loopback", "wrong_direction", "bad_answer"} {
		t.Run(mode, func(t *testing.T) {
			ids := [2]instance{fresh(t), fresh(t)}
			x := begin(t, ids, "host", [2]addr{})
			b, a := x.ends[0], x.ends[1]
			if b.bound.Addr() != a.bound.Addr() || b.bound.Port() == a.bound.Port() {
				t.Fatal("expected distinct ports on one IP")
			}
			plan := func(i int) *checkPlan {
				return &checkPlan{PeerLeaf: fixtureCertificate(t, ids[1-i]).Certificate[0], Consent: true, DropRequests: mode == "no_reply"}
			}
			b.send(t, setup{Plan: x.plans[0], Check: plan(0)})
			req := setup{Plan: x.plans[1], Offer: b.read(t, "card").Card, Check: plan(1)}
			var reject error
			switch mode {
			case "same_endpoint":
				req.Plan.Remote = req.Plan.Local
				reject = errUnknownMapping
			case "self":
				req.Plan.Peer = req.Plan.Self
				reject = errDenied
			case "wrong_pin":
				req.Plan.Peer = digest(req.Offer)
				reject = errDenied
			case "expired":
				req.Plan.Until = time.Now().Unix()
				reject = errDenied
			case "declined":
				req.Check.Consent = false
				reject = errDenied
			case "non_loopback":
				req.Plan.Remote = netip.AddrPortFrom(netip.MustParseAddr("192.0.2.1"), b.bound.Port())
				reject = errUnknownMapping
			case "wrong_direction":
				req.Plan.Offerer = true
				reject = errDenied
			}
			a.send(t, req)
			if reject != nil {
				a.read(t, reject.Error())
				b.send(t, []byte(nil))
				b.read(t, errMissingCard.Error())
			} else if mode == "bad_answer" {
				answer := a.read(t, "card").Card
				answer[0] ^= 1
				b.send(t, answer)
				b.read(t, errDenied.Error())
				a.send(t, []byte(nil)) // no signed receipt
				a.read(t, errDenied.Error())
			} else {
				b.send(t, a.read(t, "card").Card)
				a.send(t, b.read(t, "receipt").Card)
				want := ice.CandidatePairStateSucceeded.String()
				if mode == "no_reply" {
					want = errBlocked.Error()
				}
				for _, c := range x.ends {
					c.read(t, want)
				}
				if mode == "direct" {
					for _, c := range x.ends {
						c.send(t, true)
					}
				}
			}
			for i, c := range x.ends {
				var s checkReport
				need(t, c.out.Decode(&s))
				c.finish(t, false)
				success := mode == "direct"
				if !s.Closed || s.Overlap+s.Rejected+s.Data+s.Probes != 0 || (s.Sent > 0) != (success || mode == "no_reply") ||
					(s.Dropped > 0) != (mode == "no_reply") || (s.Checks > 0) != success ||
					(s.UseCandidate > 0) != (success && i == 0) || s.Nominated != success {
					t.Fatal("unexpected socket evidence")
				}
				if _, err := os.Stat(filepath.Join(c.dir, "pairings-v3.json")); !os.IsNotExist(err) {
					t.Fatal("pairing state")
				}
				events, err := audit.NewJournal(c.dir).Query(audit.Filter{})
				if err != nil || len(events) != 1 || events[0].Action != "ice_check" || (events[0].Status == "ok") != (mode == "direct") {
					t.Fatal("unexpected audit")
				}
				t.Logf("offerer=%t sent=%d received_ice=%d dropped=%d use_candidate=%d nominated=%t data=%d closed=%t",
					i == 0, s.Sent, s.Checks, s.Dropped, s.UseCandidate, s.Nominated, s.Data, s.Closed)
			}
		})
	}
}
