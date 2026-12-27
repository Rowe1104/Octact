//go:build !octact_easytier

package transport

import (
	"context"
	"octact/core/internal/protocol"
)

func WarmOverlay() {}

func OpenOverlay(context.Context, [32]byte, bool) (Overlay, error) {
	return nil, protocol.Code("ERR_UNAVAILABLE")
}
