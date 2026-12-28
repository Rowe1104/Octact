package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"octact/core/internal/cli"
	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/node"
	"octact/core/internal/setup"
	"octact/core/ports"
)

func runV2(ctx context.Context, h ports.Host, args []string, in io.ReadCloser, out io.Writer) error {
	if args[0] == "setup" {
		return runSetup(args[1:], out)
	}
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
		return node.New(h, dir, Version).ServeMCP(ctx, in, out)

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
		return cli.Command(ctx, args, in, out, c.Call)
	}
}

func runSetup(args []string, out io.Writer) error {
	mode, value, err := cli.Setup(args)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	if mode == "--skills-dir" {
		n, err := setup.Export(value)
		if err != nil {
			return err
		}
		return enc.Encode(map[string]any{"skills_dir": value, "skills_written": n})
	}
	m, err := setup.Current()
	if err != nil {
		return err
	}
	switch mode {
	case "--list":
		return enc.Encode(m.List())
	case "--prompt":
		_, err = fmt.Fprintln(out, m.Prompt())
		return err
	}
	remove := mode == "--remove"
	result, err := m.Change(setup.Request{Agent: value, InstallMCP: !remove, InstallSkills: !remove}, remove)
	if err != nil {
		return err
	}
	if err := enc.Encode(result); err != nil {
		return err
	}
	for _, r := range result.Results {
		if r.Error != "" {
			return errors.New("ERR_SETUP_FAILED")
		}
	}
	return nil
}
