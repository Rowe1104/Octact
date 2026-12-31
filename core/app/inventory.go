package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"octact/core/internal/cli"
	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/node"
	"octact/core/internal/setup"
	"octact/core/ports"
)

func sameCleanPath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func runV2(ctx context.Context, h ports.Host, args []string, in io.ReadCloser, out io.Writer) error {
	if ports.StatusOnly(h) {
		if err := cli.CheckStatusCommand(args); err != nil {
			return err
		}
	}
	if args[0] == "setup" {
		return runSetup(h, args[1:], out)
	}
	if args[0] == "mcp" {
		if len(args) == 3 && args[1] == "--instance-dir" && filepath.IsAbs(args[2]) && filepath.Clean(args[2]) == args[2] {
			return node.New(h, args[2], Version).ServeMCP(ctx, in, out)
		}
		if len(args) != 1 {
			return errors.New("ERR_INVALID_PARAMS")
		}
		dir, err := config.Home()
		if err != nil {
			return err
		}
		return node.New(h, dir, Version).ServeMCP(ctx, in, out)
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

func runSetup(h ports.Host, args []string, out io.Writer) error {
	mode, value, err := cli.Setup(args)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	limited := ports.StatusOnly(h)
	if mode == "--skills-dir" {
		export := setup.Export
		if limited {
			export = setup.ExportStatus
		}
		n, err := export(value)
		if err != nil {
			return err
		}
		return enc.Encode(map[string]any{"skills_dir": value, "skills_written": n})
	}
	var m setup.Manager
	if limited {
		m, err = setup.CurrentStatus()
	} else {
		m, err = setup.CurrentFor(h)
	}
	if err != nil {
		return err
	}
	if dir, err := config.Home(); err == nil {
		if def, err := config.DefaultHome(); err != nil || !sameCleanPath(dir, def) {
			m.InstanceDir = dir
		}
	} else if limited {
		return err
	}
	switch mode {
	case "--list":
		return enc.Encode(m.List())
	case "--prompt":
		m.Locale = ports.SystemLocale(h)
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
