//go:build octact_native && octact_ice_lab

package node

import (
	"context"
	"crypto/tls"
	"net"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
	"octact/core/internal/transport"
)

// StartInviteICELab is only for the isolated two-process loopback experiment.
// The lab supplies a nominated, source-filtered packet path and a private
// instance. Never bind a replacement socket, even on startup failure.
func (e *Engine) StartInviteICELab(ctx context.Context, socket net.PacketConn, local, remote, self, peer string) error {
	if socket == nil || !config.InviteEndpoint(local) || !config.InviteEndpoint(remote) || !config.ValidFingerprint(self) || !config.ValidFingerprint(peer) {
		return protocol.ErrParams
	}
	pair, err := transport.NewInviteUDP(local, remote)
	if err != nil || !pair.Matches(socket.LocalAddr(), pair.Peer()) {
		return protocol.ErrParams
	}
	q := &inviteQUIC{InviteUDP: pair}
	return e.start(ctx, startOptions{endpoint: &inviteEndpoint{
		peer: peer, path: &icePath{q, socket, self}, dialQUIC: q.dial, dialer: &transport.PeerDialer{},
	}})
}

type icePath struct {
	*inviteQUIC
	socket net.PacketConn
	self   string
}

func (p *icePath) listen(_ context.Context, cfg *tls.Config) (net.Listener, error) {
	if config.NodeID(cfg.Certificates[0].Certificate[0]) != p.self {
		return nil, protocol.ErrAuth
	}
	if !p.Matches(p.socket.LocalAddr(), p.Peer()) {
		return nil, protocol.ErrParams
	}
	return p.listenOn(p.socket, cfg)
}
