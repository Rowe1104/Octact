package app

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"octact/core/internal/cli"
	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/mcp"
	"octact/core/internal/node"
	"octact/core/ports"
)

func inventory(ctx context.Context, h ports.Host, args []string, in io.ReadCloser, out io.Writer) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	switch args[0] {
	case "serve", "v2", "mcp":
	default:
		return false, nil
	}
	dir, err := config.Home()
	if err != nil {
		return true, err
	}
	if args[0] == "serve" {
		native, ok := h.(node.Native)
		if len(args) != 1 || !ok {
			return true, errors.New("ERR_INVALID_PARAMS")
		}
		engine := node.New(native, dir, Version)
		if err = engine.Start(ctx); err != nil {
			return true, err
		}
		<-engine.Done()
		deadline, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return true, engine.Stop(deadline)
	}
	if args[0] == "mcp" {
		if len(args) != 1 {
			return false, nil
		}
		if _, err = os.Lstat(filepath.Join(dir, "runtime.json")); os.IsNotExist(err) && os.Getenv("OCTACT_HOME") == "" {
			return false, nil
		}
	}
	c, err := localapi.Client(h, dir)
	if err != nil {
		return true, errors.New("ERR_NODE_UNREACHABLE")
	}
	if args[0] == "mcp" {
		return true, mcp.ServeInventory(ctx, in, out, Version, c.Call)
	}
	return true, cli.Inventory(ctx, args[1:], in, out, c.Call)
}
