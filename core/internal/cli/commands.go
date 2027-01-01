package cli

import (
	"context"
	"encoding/json"
	"io"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"octact/core/internal/protocol"
)

func StatusUsage() string {
	return `Octact experimental LAN status CLI
  serve [--listen <local IPv4:port>]  Start in the foreground
    [--file-dir <private directory> <grant> ...]
    Grants: --upload <node ID> <local name> <remote directory>
            --download <node ID> <remote file> <local name>
    Or: --allow-exec <paired node ID> (repeat for each trusted target)
  mcp [--instance-dir <absolute path>] [--files | --exec]  Read-only unless explicitly enabled
  v2 fs_transfer -                    Use a grant on the running node
  v2 exec -                           Explicit remote host required (stdin JSON only)
  setup [--list | --agent orca | --remove orca | --skills-dir <dir> | --prompt]
  hosts [list | add - [--alias <name>] | rm <host> | code]
  status [host]
  audit [--host <alias>] [--action <act>] [--limit <1..2000>] [--export jsonl|csv]
  reset-token
  v2 <action> [json|-]                See version for available actions
  version
Connection codes are secret. Use trusted input and output only.
`
}

// CheckStatusCommand runs before opening a client or entering setup/stdio.
// Keep credentials off the command line and reject raw, unlisted API paths.
func CheckStatusCommand(args []string) error {
	if len(args) == 0 {
		return protocol.ErrParams
	}
	switch args[0] {
	case "setup":
		mode, value, err := Setup(args[1:])
		if err != nil {
			return err
		}
		if (mode == "--agent" || mode == "--remove") && value != "orca" {
			return protocol.ErrUnavailable
		}
		return nil
	case "serve", "status", "audit", "reset-token", "mcp":
		return nil
	case "hosts":
		if len(args) > 2 && args[1] == "add" && args[2] != "-" {
			return protocol.ErrParams
		}
		return nil
	case "v2":
		args = args[1:]
		if len(args) == 2 && (args[0] == "fs_transfer" || args[0] == "exec") && args[1] == "-" {
			return nil
		}
	}
	if len(args) == 0 || !slices.Contains(protocol.StatusMethods(), args[0]) {
		return protocol.ErrUnavailable
	}
	if args[0] == "hosts_add" && (len(args) != 2 || args[1] != "-") {
		return protocol.ErrParams
	}
	return nil
}

func Usage() string {
	name := "octact"
	if runtime.GOOS == "windows" {
		name = "octact-cli.exe"
	}
	extra := ""
	if len(protocol.InviteMethods()) != 0 {
		extra = "  invite-id                     Print the stopped instance's public fingerprint\n" +
			"  serve --invite-tcp <local IP:port> <peer IP:port> <peer fingerprint>\n" +
			"  serve --invite-quic <local UDP IP:port> <peer UDP IP:port> <peer fingerprint>\n" +
			"                                Serve only pinned status invitations\n" +
			"  v2 invite_<action> -          Read invitation JSON from trusted stdin\n"
	}
	return "Usage: " + name + ` <command>
  serve                         Start the node
` + extra + `  mcp                           Serve MCP over stdio
  setup [--list | --agent <id|all> | --remove <id> | --skills-dir <dir> | --prompt]
    IDs: orca, claude-code, codex, cursor, antigravity
  hosts [list | add <code|-> [--alias <name>] | rm <host> | code]
  status [host]
  exec [--host <alias>] <command...>
  audit [--host <alias>] [--action <act>] [--limit <1..2000>] [--export jsonl|csv]
  reset-token
  v2 <action> [json|-]          Call the loopback API directly
  update check | download <dir> Verify an installer without launching it
  version
`
}

func Setup(args []string) (string, string, error) {
	if len(args) == 0 {
		return "--list", "", nil
	}
	if len(args) == 1 && (args[0] == "--list" || args[0] == "--prompt") {
		return args[0], "", nil
	}
	if len(args) == 2 && args[1] != "" {
		switch args[0] {
		case "--agent", "--remove", "--skills-dir":
			return args[0], args[1], nil
		}
	}
	return "", "", protocol.ErrParams
}

func parse(args []string, in io.Reader) (string, protocol.Object, error) {
	p := protocol.Object{}
	if len(args) == 0 {
		return "", nil, protocol.ErrParams
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "hosts":
		switch {
		case len(args) == 0 || len(args) == 1 && args[0] == "list":
			p["ping"] = true
			return "hosts_list", p, nil
		case len(args) == 1 && args[0] == "code":
			return "connection_code", p, nil
		case len(args) == 2 && args[0] == "rm" && args[1] != "":
			p["host"] = args[1]
			return "hosts_delete", p, nil
		case (len(args) == 2 || len(args) == 4 && args[2] == "--alias" && args[3] != "") && args[0] == "add":
			code := args[1]
			if code == "-" {
				data, err := io.ReadAll(io.LimitReader(in, 65537))
				if err != nil || len(data) > 65536 {
					return "", nil, protocol.ErrParams
				}
				code = strings.TrimSpace(string(data))
			}
			if code == "" {
				return "", nil, protocol.ErrParams
			}
			p["code"] = code
			if len(args) == 4 {
				p["alias"] = args[3]
			}
			return "hosts_add", p, nil
		}
	case "status":
		if len(args) == 1 && args[0] != "" {
			p["host"] = args[0]
		} else if len(args) != 0 {
			return "", nil, protocol.ErrParams
		}
		return "host_status", p, nil
	case "exec":
		if len(args) > 0 && args[0] == "--host" {
			if len(args) < 3 || args[1] == "" {
				return "", nil, protocol.ErrParams
			}
			p["host"] = args[1]
			args = args[2:]
		}
		if len(args) > 0 && args[0] == "--" {
			args = args[1:]
		}
		if len(args) == 0 || args[0] == "" {
			return "", nil, protocol.ErrParams
		}
		if len(args) == 1 {
			p["command"] = args[0]
		} else {
			p["argv"] = args
		}
		return "exec", p, nil
	case "audit":
		action := "audit_query"
		for len(args) > 0 {
			if len(args) < 2 || args[1] == "" {
				return "", nil, protocol.ErrParams
			}
			flag, val := args[0], args[1]
			args = args[2:]
			key := strings.TrimPrefix(flag, "--")
			if key == "export" {
				key = "format"
			}
			if p[key] != nil {
				return "", nil, protocol.ErrParams
			}
			switch flag {
			case "--host", "--action":
				p[key] = val
			case "--limit":
				n, err := strconv.Atoi(val)
				if err != nil || n < 1 || n > 2000 {
					return "", nil, protocol.ErrParams
				}
				p[key] = n
			case "--export":
				if val != "csv" && val != "jsonl" {
					return "", nil, protocol.ErrParams
				}
				p[key] = val
				action = "audit_export"
			default:
				return "", nil, protocol.ErrParams
			}
		}
		return action, p, nil
	case "reset-token":
		if len(args) == 0 {
			return "reset_token", p, nil
		}
	default:
		return "", nil, protocol.ErrUnavailable
	}
	return "", nil, protocol.ErrParams
}

func Command(ctx context.Context, args []string, in io.Reader, out io.Writer, call func(context.Context, string, string, json.RawMessage) (json.RawMessage, error)) error {
	action, params, err := parse(args, in)
	if err == protocol.ErrUnavailable {
		return Run(ctx, args, in, out, call)
	}
	if err != nil {
		return err
	}
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	res, err := call(ctx, "cli", action, data)
	if err != nil {
		return err
	}
	if action == "audit_export" || action == "connection_code" {
		var payload struct{ Code, Content *string }
		if json.Unmarshal(res, &payload) != nil {
			return protocol.ErrInternal
		}
		if action == "audit_export" && payload.Content != nil {
			_, err = io.WriteString(out, *payload.Content)
			return err
		}
		if action == "connection_code" && payload.Code != nil {
			_, err = io.WriteString(out, *payload.Code+"\n")
			return err
		}
		return protocol.ErrInternal
	}
	return json.NewEncoder(out).Encode(res)
}
