package app

import (
	"context"
	"errors"
	"io"
	"time"

	"octact/core/internal/cli"
	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/mcp"
	"octact/core/internal/node"
	"octact/core/ports"
)

func runV2(ctx context.Context, h ports.Host, args []string, in io.ReadCloser, out io.Writer) error {
	dir, err := config.Home()
	if err != nil {
		return err
	}
	switch args[0] {
	case "serve":
		if len(args) != 1 {
			return errors.New("ERR_INVALID_PARAMS")
		}
		engine := node.New(h, dir, Version)
		if err = engine.Start(ctx); err != nil {
			return err
		}
		<-engine.Done()
		deadline, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return engine.Stop(deadline)

	case "mcp":
		if len(args) != 1 {
			return errors.New("ERR_INVALID_PARAMS")
		}
		c, err := localapi.Client(h, dir)
		if err != nil {
			return errors.New("ERR_NODE_UNREACHABLE")
		}
		return mcp.Serve(ctx, in, out, Version, c.Call)

	case "v2":
		c, err := localapi.Client(h, dir)
		if err != nil {
			return errors.New("ERR_NODE_UNREACHABLE")
		}
		return cli.Run(ctx, args[1:], in, out, c.Call)

	default:
		c, err := localapi.Client(h, dir)
		if err != nil {
			return errors.New("ERR_NODE_UNREACHABLE")
		}
		return cli.Run(ctx, args, in, out, c.Call)
	}
}
