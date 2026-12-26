package cli

import (
	"context"

	"octact/core/internal/protocol"
)

type exporter interface {
	ExportJPEG(context.Context, string, protocol.Reply) error
}

func (o Options) capture(ctx context.Context, c *Command) (CallResponse, error) {
	b, ok := o.Backend.(exporter)
	if !ok {
		return CallResponse{}, ErrUnavailable
	}
	r, e := o.Backend.Call(ctx, c.Call)
	if e == nil && r.Error == nil {
		e = b.ExportJPEG(ctx, c.Output, r)
	}
	return r, e
}
