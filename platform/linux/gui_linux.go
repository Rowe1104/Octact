package main

import (
	"context"
	"os"

	"octact/core/ports"
	"octact/platform/internal/uds"
)

// Only desktop builds receive all three digests. An ordinary CLI must
// never inherit GUI privileges just because a desktop package is present.
var helperSHA256, portalSHA256, x11SHA256 string

func (h platform) GUI(ctx context.Context) ports.Desktop {
	backend := h.Desktop()
	if backend == "headless" || os.Getenv("XDG_SESSION_ID") == "" || os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		return nil
	}
	switch backend {
	case "wayland":
		if os.Getenv("WAYLAND_DISPLAY") == "" {
			return nil
		}
	case "x11":
		if os.Getenv("DISPLAY") == "" {
			return nil
		}
	default:
		return nil
	}
	return uds.GUI(ctx, uds.GUIHashes{Helper: helperSHA256, Portal: portalSHA256, X11: x11SHA256}, backend)
}
