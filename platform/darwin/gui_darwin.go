package main

import (
	"context"

	"octact/core/ports"
	"octact/platform/internal/uds"
)

var helperSHA256 string

func (h platform) GUI(ctx context.Context, headless bool) ports.Desktop {
	if headless || h.Desktop() != "aqua" {
		return nil
	}
	return uds.GUI(ctx, "/Applications/Octact.app/Contents/Helpers/OctactGUI", helperSHA256, "aqua")
}
