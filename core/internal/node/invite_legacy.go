//go:build !octact_native

package node

import (
	"context"

	"octact/core/internal/protocol"
)

func (*Engine) StartInviteTCP(context.Context, string, string, string) error {
	return protocol.ErrParams
}

func (*Engine) StartInviteQUIC(context.Context, string, string, string) error {
	return protocol.ErrParams
}

func (*Engine) openInvites() (inviteHandler, error) { return nil, nil }
