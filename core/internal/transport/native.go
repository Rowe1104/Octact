//go:build octact_native

package transport

import (
	"context"
	"net"

	"octact/core/internal/config"
	"octact/core/ports"
)

const BuildPolicy = NativeTCP

func NewPeerStack(_ context.Context, cfg config.Settings, _ func(net.Conn), _ ports.Network) (MeshRuntime, *PeerDialer) {
	return nil, NativePeerDialer(cfg.ListenAddr)
}
