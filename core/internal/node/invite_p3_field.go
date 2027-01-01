//go:build octact_native && octact_ice_lab

package node

import (
	"context"
	"net"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
	"octact/core/internal/transport"
)

// StartFieldStatus serves only an existing nominated path and its pinned
// identity. The issuer has already created the single invitation offline.
func (e *Engine) StartFieldStatus(ctx context.Context, pc net.PacketConn, pair *transport.InviteUDP, self, peer string, issuer bool, trace func(string, string)) error {
	if pair == nil || pc == nil || !config.ValidFingerprint(self) || !config.ValidFingerprint(peer) || self == peer || !pair.Matches(pc.LocalAddr(), pair.Peer()) {
		return protocol.ErrParams
	}
	q := &inviteQUIC{InviteUDP: pair}
	return e.start(ctx, startOptions{endpoint: &inviteEndpoint{
		peer: peer, path: &icePath{q, pc, self}, dialQUIC: q.dial, dialer: &transport.PeerDialer{}, trace: trace,
		allowLocal: func(action string) bool {
			// The issuer's reverse status check must find no outbound grant.
			if issuer {
				return action == "invite_status" || action == "invite_revoke"
			}
			return action == "invite_redeem" || action == "invite_recover" || action == "invite_status" || action == "invite_forget"
		},
	}})
}

// NewFieldEngine defers reporting any audit write failure to the caller
// so that the foreground command can release resources before logging.
func NewFieldEngine(host Native, dir, version string) (*Engine, func() bool) {
	e := New(host, dir, version)
	return e, e.log.CaptureFieldFailures()
}
