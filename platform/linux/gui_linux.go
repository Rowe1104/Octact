package main

import (
	"context"
	"os"

	"octact/core/ports"
	"octact/platform/internal/uds"
)

var helperSHA256 string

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
	return uds.GUI(ctx, "/usr/libexec/octact/gui-helper", helperSHA256, backend)
}
