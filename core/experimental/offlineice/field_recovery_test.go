//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

func TestFieldRecoveryPolicy(t *testing.T) {
	if fieldResult(errors.Join(context.Canceled, protocol.ErrOutcomeUnknown)) != "ERR_OUTCOME_UNKNOWN" {
		t.Fatal("shutdown masked an unknown delivery")
	}
	p := approval{Self: digest([]byte("reader")), Peer: digest([]byte("issuer")), Local: netip.AddrPortFrom(loop, 3100), Remote: netip.AddrPortFrom(loop, 3101), Until: time.Now().Add(time.Minute).Unix()}
	i := config.Invite{Issuer: p.Peer, Peer: p.Self, ID: strings.Repeat("a", 32), Secret: config.Secret(), Expires: p.Until,
		InviteAddresses: config.InviteAddresses{UDP: p.Remote.String(), PeerUDP: p.Local.String()}}
	for _, tc := range []struct {
		mode  string
		calls int
		want  error
	}{
		{"expired", 0, context.DeadlineExceeded}, {"confirm", 2, nil}, {"auth", 1, protocol.ErrAuth}, {"canceled", 1, protocol.ErrOutcomeUnknown},
		{"extra", 2, protocol.ErrOutcomeUnknown}, {"busy", 2, protocol.ErrOutcomeUnknown}, {"wrong_id", 2, protocol.ErrOutcomeUnknown},
		{"wrong_peer", 2, protocol.ErrOutcomeUnknown}, {"wrong_endpoint", 0, errDenied},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			invite := i
			if tc.mode == "wrong_endpoint" {
				invite.UDP = "127.0.0.1:3123"
			}
			f := fieldRun{s: &socket{policy: p}, invite: invite.Code(), mark: func(string, string) {}}
			if tc.mode == "expired" {
				f.s.window.Store(&packetWindow{ctx, time.Now().Add(-time.Second)})
			}
			var count int
			var card []byte
			err := f.redeem(ctx, func(got context.Context, source, action string, args json.RawMessage) (json.RawMessage, error) {
				count++
				if source != "cli" || got != ctx {
					t.Fatal("changed source or deadline")
				}
				if count == 1 {
					if action != "invite_redeem" {
						t.Fatal("wrong action")
					}
					card = bytes.Clone(args)
					if tc.mode == "auth" {
						return nil, protocol.ErrAuth
					}
					if tc.mode == "canceled" {
						cancel()
					}
					return nil, errors.New("ERR_OUTCOME_UNKNOWN")
				}
				if count != 2 || action != "invite_recover" || !bytes.Equal(card, args) {
					t.Fatal("replayed or changed invitation")
				}
				reply := map[string]string{"peer": p.Peer, "id": i.ID}
				switch tc.mode {
				case "extra":
					reply["unexpected"] = "reject"
				case "busy":
					return nil, protocol.ErrBusy
				case "wrong_id":
					reply["id"] = strings.Repeat("b", 32)
				case "wrong_peer":
					reply["peer"] = p.Self
				}
				return json.Marshal(reply)
			})
			if err != tc.want || count != tc.calls {
				t.Fatal("unsafe recovery transition")
			}
		})
	}
}

// Windows process launchers must select BOM-free UTF-8 before starting
// redirected standard input. A prefixed identity is not a UDP failure.
func TestFieldBOM(t *testing.T) {
	for _, ip := range []netip.Addr{loop, netip.IPv6Loopback()} {
		t.Run(family(ip), func(t *testing.T) {
			s := labSocket(t, ip)
			a := endpoint(s.LocalAddr())
			need(t, s.Close())
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			p := launchField(t, ctx, "issue", "bom", a, addr{})
			p.take(t, "pin")
			p.take(t, "identity")
			p.send(t, "\ufeffpin "+digest([]byte("synthetic")))
			got := p.finish(t, false)
			if got["stage"] != "identity" || got["result"] != "ERR_AUTH" || got["sent"] != "0" || got["probes"] != "0" {
				t.Fatal("unexpected preamble handling")
			}
			checkReleased(t, a)
			t.Log("UTF-8 BOM refused at identity, probes=0 sent=0 cleanup=1 rebound=1")
		})
	}
}
