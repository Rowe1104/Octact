package cli

import (
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"octact/core/internal/protocol"
)

type Command struct {
	Name                 string
	JSON, Follow, Write  bool
	Call                 CallRequest
	Source, Root, Output string
	Action               string
	Args                 protocol.Object
}

type syntax struct {
	method           string
	values, switches string
	write            bool
}

var commands = map[string]syntax{
	"integrate":      {values: "target", switches: "preview apply remove"},
	"audit search":   {values: "from to direction subject method request_id result cursor export"},
	"process list":   {method: "process.list"},
	"process launch": {method: "process.launch", write: true},
	"process kill":   {method: "process.kill", write: true},
	"pty open":       {method: "pty.open", write: true},
	"pty write":      {method: "pty.write", write: true},
	"pty read":       {method: "pty.read"},
	"pty resize":     {method: "pty.resize", write: true},
	"pty close":      {method: "pty.close", write: true},
	"tunnel open":    {method: "tunnel.open", write: true},
	"tunnel list":    {method: "tunnel.list"},
	"tunnel close":   {method: "tunnel.close", write: true},
	"hosts":          {},
	"gui windows":    {method: "gui.windows"},
	"gui wait":       {method: "gui.wait"},
	"gui snapshot":   {method: "gui.snapshot"},
	"gui ocr":        {method: "gui.ocr"},
	"gui capture":    {method: "gui.capture", values: "output"},
	"gui act":        {method: "gui.act", write: true},
	"status":         {method: "node.status"},
	"doctor":         {method: "node.doctor"},
	"request-status": {method: "node.request_status"},
	"exec":           {method: "exec.run", write: true},
	"sync manifest":  {method: "sync.manifest"},
	"sync apply":     {method: "sync.apply", values: "source root", write: true},
	"log tail":       {method: "log.tail", switches: "follow"},
	"identity":       {},
	"inspect":        {},
	"pending":        {},
	"peers":          {values: "direction"},
	"serve":          {values: "listen", switches: "off", write: true},
	"invite":         {values: "grant", write: true},
	"pair":           {values: "name", switches: "stdin", write: true},
	"approve":        {values: "id fp", write: true},
	"reject":         {values: "id", write: true},
	"grant":          {values: "fp generation scopes", write: true},
	"revoke":         {values: "fp", write: true},
	"forget":         {values: "name", write: true},
	"policy check":   {},
	"policy apply":   {write: true},
	"pause":          {write: true},
	"resume":         {write: true},
}

// Reject recognizable credentials even inside quoted scripts or decoded JSON.
// Arbitrary positional secrets cannot be inferred. Use --params-stdin for those.
var sensitive = regexp.MustCompile(`(?i)octact://pair|(?:^|[\s"'])(?:--?)?(?:[\w-]*[_-])?(?:pass(?:word|wd)?|secret|token|tok|api[_-]?key|private[_-]?key|authorization)(?:["']?\s*[:=]|\s|$)|bearer\s+`)

func wantsJSON(args []string) bool {
	if len(args) > 0 && args[0] == "mcp" {
		return false
	}
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "--json" {
			return true
		}
	}
	return false
}

func flags(spec syntax, args []string) (map[string]string, []string, error) {
	values := spec.values
	switches := spec.switches + " json"
	if spec.method != "" {
		values += " target timeout-ms"
		if spec.write {
			values += " request-id"
		}
		if spec.method != "sync.apply" {
			values += " params"
			switches += " params-stdin"
		}
	}
	vals, opts := strings.Fields(values), strings.Fields(switches)
	f := map[string]string{}
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		if a == "--" && spec.method == "exec.run" && len(args) > 0 {
			return f, args, nil
		}
		key, flag := strings.CutPrefix(a, "--")
		key, val, eq := strings.Cut(key, "=")
		if !flag || f[key] != "" {
			return nil, nil, protocol.ErrParams
		}
		switch {
		case slices.Contains(opts, key) && !eq:
			f[key] = "true"
		case slices.Contains(vals, key):
			if !eq {
				if len(args) == 0 || strings.HasPrefix(args[0], "--") {
					return nil, nil, protocol.ErrParams
				}
				val, args = args[0], args[1:]
			}
			if val == "" {
				return nil, nil, protocol.ErrParams
			}
			f[key] = val
		default:
			return nil, nil, protocol.ErrParams
		}
	}
	return f, nil, nil
}

// Parse never consumes stdin for pairing. Only the exclusive TTY can do so.
func Parse(args []string, stdin io.Reader) (*Command, error) {
	if len(args) == 0 {
		return nil, protocol.ErrParams
	}
	for _, a := range args {
		if !utf8.ValidString(a) || strings.ContainsRune(a, utf8.RuneError) {
			return nil, protocol.ErrEncoding
		}
		if strings.ContainsRune(a, 0) || sensitive.MatchString(a) {
			return nil, protocol.ErrParams
		}
	}
	name, args := args[0], args[1:]
	if strings.Contains(name, " ") {
		return nil, protocol.ErrMethod
	}
	if name == "mcp" && len(args) == 0 {
		return &Command{Name: name}, nil
	}
	if (name == "gui" || name == "policy" || name == "sync" || name == "log" || name == "process" || name == "pty" || name == "tunnel" || name == "audit") && len(args) > 0 {
		name += " " + args[0]
		args = args[1:]
	}
	spec, ok := commands[name]
	if !ok {
		return nil, protocol.ErrMethod
	}
	f, argv, err := flags(spec, args)
	if err != nil {
		return nil, err
	}
	cmd := &Command{Name: name, JSON: f["json"] != "", Write: spec.write, Follow: f["follow"] != "",
		Call: CallRequest{Method: spec.method, Target: DefaultTarget, TimeoutMS: DefaultTimeoutMS}}
	delete(f, "json")
	if name == "integrate" {
		if len(f) != 2 || f["target"] == "" {
			return nil, protocol.ErrParams
		}
		for k := range f {
			if k != "target" {
				cmd.Action = k
			}
		}
		cmd.Call.Target = f["target"]
		return cmd, nil
	}
	if name == "hosts" {
		return cmd, nil
	}
	if spec.method == "" {
		if err := cmd.admin(f); err != nil {
			return nil, err
		}
		return cmd, nil
	}
	req := &cmd.Call
	if target := f["target"]; target != "" {
		if !protocol.ValidAlias(target) {
			return nil, protocol.ErrParams
		}
		req.Target = target
	}
	if raw := f["timeout-ms"]; raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > MaxTimeoutMS || strconv.Itoa(n) != raw {
			return nil, protocol.ErrParams
		}
		req.TimeoutMS = n
	}
	req.RequestID = f["request-id"]
	if req.RequestID != "" && !protocol.ValidUUIDv7(req.RequestID) {
		return nil, protocol.ErrParams
	}
	if name == "sync apply" {
		cmd.Source, cmd.Root = f["source"], f["root"]
		if !protocol.AbsolutePath(cmd.Source) || !protocol.AbsolutePath(cmd.Root) {
			return nil, protocol.ErrParams
		}
		return cmd, nil
	}
	if argv != nil && (f["params"] != "" || f["params-stdin"] != "") || f["params"] != "" && f["params-stdin"] != "" {
		return nil, protocol.ErrParams
	}
	req.Payload = protocol.Object{}
	switch {
	case argv != nil:
		a := make([]any, len(argv))
		for i, s := range argv {
			a[i] = s
		}
		req.Payload["argv"] = a
	case f["params"] != "":
		req.Payload, err = protocol.ParseStrictJSON([]byte(f["params"]), protocol.MaxControl)
	case f["params-stdin"] != "":
		if stdin == nil {
			return nil, protocol.ErrParams
		}
		raw, readErr := io.ReadAll(io.LimitReader(stdin, protocol.MaxControl+1))
		defer clear(raw)
		if readErr != nil {
			return nil, ErrIO
		}
		req.Payload, err = protocol.ParseStrictJSON(raw, protocol.MaxControl)
	}
	if err != nil {
		return nil, err
	}
	if _, ok := req.Payload["stream"]; ok {
		return nil, protocol.ErrParams
	}
	if name == "gui capture" {
		cmd.Output = f["output"]
		if !protocol.AbsolutePath(cmd.Output) {
			return nil, protocol.ErrParams
		}
		if err = protocol.CaptureStream(req.Payload); err != nil {
			return nil, err
		}
	}
	if err := protocol.ValidateMethodPayload(req.Method, req.Payload); err != nil {
		return nil, err
	}
	if f["params"] != "" {
		for _, v := range req.Payload {
			if s, ok := v.(string); ok && sensitive.MatchString(s) {
				return nil, protocol.ErrParams
			}
			if a, ok := v.([]any); ok {
				for _, item := range a {
					if s, ok := item.(string); ok && sensitive.MatchString(s) {
						return nil, protocol.ErrParams
					}
				}
			}
		}
	}
	return cmd, nil
}

func (c *Command) admin(f map[string]string) error {
	values := strings.Fields(commands[c.Name].values)
	c.Name, c.Action, _ = strings.Cut(c.Name, " ")
	c.Args = protocol.Object{}
	for _, key := range values {
		v := f[key]
		if c.Name == "audit" {
			if v == "" && (key == "from" || key == "to") {
				return protocol.ErrParams
			}
			if v != "" {
				c.Args[key] = v
			}
			continue
		}
		if v == "" && (key == "grant" || key == "listen") {
			continue
		}
		if v == "" {
			return protocol.ErrParams
		}
		switch key {
		case "direction":
			if v != "inbound" && v != "outbound" {
				return protocol.ErrParams
			}
		case "listen":
			if !protocol.ValidPrivateHostPort(v) {
				return protocol.ErrParams
			}
		case "fp":
			if !protocol.ValidFingerprint(v) {
				return protocol.ErrParams
			}
		case "id":
			if strings.IndexFunc(v, unicode.IsControl) >= 0 || strings.IndexFunc(v, unicode.IsSpace) >= 0 {
				return protocol.ErrParams
			}
		case "name":
			if v == DefaultTarget || !protocol.ValidAlias(v) {
				return protocol.ErrParams
			}
		case "generation":
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil || n == 0 || strconv.FormatUint(n, 10) != v {
				return protocol.ErrParams
			}
			c.Args[key] = n
			continue
		case "scopes", "grant":
			var scopes []string
			for scope := range strings.SplitSeq(v, ",") {
				switch scope {
				case "readonly", "exec", "sync", "gui.inspect", "gui.input", "tunnel":
				default:
					return protocol.ErrParams
				}
				if !slices.Contains(scopes, scope) {
					scopes = append(scopes, scope)
				}
			}
			if !slices.Contains(scopes, "readonly") || slices.Contains(scopes, "gui.input") && !slices.Contains(scopes, "gui.inspect") {
				return protocol.ErrParams
			}
			c.Args[key] = scopes
			continue
		}
		c.Args[key] = v
	}
	if c.Name == "pair" && f["stdin"] == "" {
		return protocol.ErrParams
	}
	if c.Name == "serve" {
		if (f["off"] == "") == (f["listen"] == "") {
			return protocol.ErrParams
		}
		if f["off"] != "" {
			c.Args["off"] = true
		}
	}
	return nil
}
