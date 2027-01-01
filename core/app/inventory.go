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
	"octact/core/internal/mcp"
	"octact/core/internal/node"
	"octact/core/internal/protocol"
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
		files := ports.StatusOnly(h) && args[len(args)-1] == "--files"
		commands := ports.StatusOnly(h) && args[len(args)-1] == "--exec"
		if files || commands {
			args = args[:len(args)-1]
		}
		var dir string
		if len(args) == 3 && args[1] == "--instance-dir" && filepath.IsAbs(args[2]) && filepath.Clean(args[2]) == args[2] {
			dir = args[2]
		} else if len(args) == 1 {
			var err error
			if dir, err = config.Home(); err != nil {
				return err
			}
		} else {
			return protocol.ErrParams
		}
		if files || commands {
			// The authority belongs to this particular foreground process.
			// Do not cross restarts or fall back to a standalone snapshot.
			rt, running, err := localapi.Running(ctx, h, dir)
			if err != nil && err.Error() == protocol.ErrAuth.Error() {
				return protocol.ErrAuth
			}
			if err != nil || !running {
				return protocol.ErrUnreachable
			}
			if commands {
				if !rt.LANExec {
					return protocol.ErrUnavailable
				}
				return mcp.ServeLANExec(ctx, in, out, Version, rt.Call)
			}
			if !rt.LANFiles {
				return protocol.ErrUnavailable
			}
			return mcp.ServeLANFiles(ctx, in, out, Version, rt.Call)
		}
		return node.New(h, dir, Version).ServeMCP(ctx, in, out)
	}
	dir, err := config.Home()
	if err != nil {
		return err
	}
	if node.NativeOnly && args[0] == "invite-id" {
		if _, limited := h.(ports.LANOnly); limited || ports.StatusOnly(h) || len(args) != 1 {
			return protocol.ErrParams
		}
		// Bootstrap a local identity without opening a wildcard listener
		// or printing a legacy code. The instance must be stopped.
		s, err := config.Open(h, dir)
		if err != nil {
			return err
		}
		id := s.Settings().NodeID
		if err = s.Close(); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, id)
		return err
	}
	switch args[0] {
	case "serve":
		engine := node.New(h, dir, Version)
		if len(args) == 1 {
			err = engine.Start(ctx)
		} else if node.NativeOnly && len(args) == 5 && args[1] == "--invite-tcp" {
			err = engine.StartInviteTCP(ctx, args[2], args[3], args[4])
		} else if node.NativeOnly && len(args) == 5 && args[1] == "--invite-quic" {
			err = engine.StartInviteQUIC(ctx, args[2], args[3], args[4])
		} else if ports.StatusOnly(h) && args[1] == "--file-dir" && len(args) >= 7 {
			err = engine.StartLANFiles(ctx, args[2], args[3:])
		} else if ports.StatusOnly(h) && args[1] == "--allow-exec" {
			err = engine.StartLANExec(ctx, args[1:])
		} else {
			return protocol.ErrParams
		}
		if err != nil {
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
		if ports.StatusOnly(h) && (args[1] == "fs_transfer" && !c.LANFiles || args[1] == "exec" && !c.LANExec) {
			return protocol.ErrUnavailable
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
