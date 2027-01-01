//go:build octact_native && octact_ice_lab

package node

import (
	"context"
	"net"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
	"octact/core/internal/transport"
)

type fieldPath struct {
	*icePath
	until   time.Time
	granted func()
}

func (p *fieldPath) pairingWindow() (time.Time, func()) { return p.until, p.granted }

// StartFieldStatus serves only an existing nominated path and its pinned
// identity. The issuer has already created the single invitation offline.
func (e *Engine) StartFieldStatus(ctx context.Context, pc net.PacketConn, pair *transport.InviteUDP, self, peer string, issuer bool, until time.Time, granted func(), trace func(string, string)) error {
	if pair == nil || pc == nil || !config.ValidFingerprint(self) || !config.ValidFingerprint(peer) || self == peer || !pair.Matches(pc.LocalAddr(), pair.Peer()) {
		return protocol.ErrParams
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !time.Now().Before(until) {
		return context.DeadlineExceeded
	}
	q := &inviteQUIC{InviteUDP: pair}
	return e.start(ctx, startOptions{endpoint: &inviteEndpoint{
		peer: peer, path: &fieldPath{&icePath{q, pc, self}, until, granted}, dialQUIC: q.dial, dialer: &transport.PeerDialer{}, trace: trace,
		allowLocal: func(action string) bool {
			// The issuer's reverse status check must find no outbound grant.
			if issuer {
				return action == "invite_status" || action == "invite_revoke"
			}
			if action == "invite_redeem" || action == "invite_recover" {
				return ctx.Err() == nil && time.Now().Before(until)
			}
			return action == "invite_status" || action == "invite_forget"
		},
	}})
}

// NewFieldEngine defers reporting any audit write failure to the caller
// so that the foreground command can release resources before logging.
func NewFieldEngine(host Native, dir, version string) (*Engine, func() bool) {
	e := New(host, dir, version)
	return e, e.log.CaptureFieldFailures()
}
