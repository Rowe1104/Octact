package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"octact/core/internal/protocol"
)

// Run owns presentation. Neither backend errors nor raw argv enter diagnostics.
func Run(ctx context.Context, args []string, o Options) int {
	if o.Stdout == nil {
		o.Stdout = io.Discard
	}
	if o.Stderr == nil {
		o.Stderr = io.Discard
	}
	cmd, err := Parse(args, o.Stdin)
	if err != nil {
		return o.fail(wantsJSON(args), "", err)
	}
	if cmd.Name == "mcp" {
		if o.RunMCP == nil {
			return o.fail(false, "", ErrUnavailable)
		}
		if err := o.RunMCP(ctx); err != nil {
			return o.fail(false, "", err)
		}
		return 0
	}
	req := &cmd.Call
	if (cmd.Write || cmd.Args != nil) && req.RequestID == "" {
		req.RequestID, err = protocol.NewUUIDv7(o.Now)
		if err != nil {
			return o.fail(cmd.JSON, "", err)
		}
	}
	if cmd.Name == "pair" {
		req.TimeoutMS = MaxTimeoutMS
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(req.TimeoutMS)*time.Millisecond)
	defer cancel()
	reply, err := o.dispatch(ctx, cmd)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if !cmd.Write {
		req.RequestID = ""
	}
	env, exit := protocol.Outcome(*req, reply, err)
	return o.emit(cmd.JSON, env, exit)
}

func (o Options) dispatch(ctx context.Context, c *Command) (CallResponse, error) {
	if c.Name == "integrate" {
		if o.Integrate == nil {
			return CallResponse{}, ErrUnavailable
		}
		result, e := o.Integrate(ctx, c.Call.Target, c.Action)
		return CallResponse{Result: result}, e
	}
	if o.Backend == nil {
		return CallResponse{}, ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return CallResponse{}, err
	}
	req := c.Call
	switch c.Name {
	case "gui capture":
		return o.capture(ctx, c)
	case "hosts":
		return protocol.HostsReply(o.Backend.Hosts(ctx))
	case "pause":
		return o.Backend.Pause(ctx, PauseRequest{CorrelationID: req.RequestID})
	case "sync apply":
		return o.Backend.SyncApply(ctx, SyncApplyRequest{Target: req.Target, TimeoutMS: req.TimeoutMS, RequestID: req.RequestID, Source: c.Source, Root: c.Root})
	}
	if c.Args != nil {
		return o.admin(ctx, c)
	}
	if !c.Follow {
		return o.Backend.Call(ctx, req)
	}
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return CallResponse{}, protocol.ErrInternal
	}
	req.Payload["stream"] = base64.RawURLEncoding.EncodeToString(token[:])
	var streamErr error
	reply, err := o.Backend.LogFollow(ctx, LogFollowRequest{Target: req.Target, TimeoutMS: req.TimeoutMS, Payload: req.Payload}, func(line string) error {
		if streamErr != nil {
			return streamErr
		}
		switch {
		case ctx.Err() != nil:
			streamErr = ctx.Err()
		case !utf8.ValidString(line) || strings.ContainsRune(line, utf8.RuneError):
			streamErr = protocol.ErrEncoding
		case len(line) > protocol.MaxLine:
			streamErr = protocol.ErrLimit
		case c.JSON:
			streamErr = writeLine(o.Stdout, protocol.Object{"event": "line", "line": line})
		default:
			if _, err := fmt.Fprintln(o.Stdout, line); err != nil {
				streamErr = ErrIO
			}
		}
		return streamErr
	})
	if streamErr != nil {
		return CallResponse{}, streamErr
	}
	return reply, err
}

func (o Options) admin(ctx context.Context, c *Command) (AdminResponse, error) {
	req := AdminRequest{RequestID: c.Call.RequestID, Verb: c.Name, Action: c.Action, Args: c.Args}
	if (c.Name == "pair" || c.Name == "invite") && (o.TTY == nil || !o.TTY.IsExclusiveTTY()) {
		return AdminResponse{}, ErrUnavailable
	}
	var revealed bool
	var revealErr error
	switch c.Name {
	case "pair":
		secret, err := o.TTY.ReadSecretLine(ctx, "Pair URI: ")
		defer clear(secret)
		if err != nil {
			return AdminResponse{}, err
		}
		uri := bytes.TrimSuffix(bytes.TrimSuffix(secret, []byte("\n")), []byte("\r"))
		if !validURI(uri) {
			return AdminResponse{}, protocol.ErrParams
		}
		req.Args["uri"] = string(uri)
		defer delete(req.Args, "uri")
	case "invite":
		req.OnReveal = func(channel context.Context, ev RevealEvent) error {
			defer clear(ev.URI)
			if revealed {
				return protocol.ErrRequest
			}
			revealed = true
			revealErr = o.show(channel, ev, req.RequestID)
			return revealErr
		}
	}
	if err := ctx.Err(); err != nil {
		return AdminResponse{}, err
	}
	reply, err := o.Backend.Admin(ctx, req)
	if err != nil || reply.Error != nil {
		return reply, err
	}
	if c.Name == "invite" {
		if !revealed {
			return AdminResponse{}, ErrUnavailable
		}
		if revealErr != nil {
			return AdminResponse{}, revealErr
		}
	}
	// Neither secret operation permits arbitrary backend fields in public results.
	if c.Name == "pair" || c.Name == "invite" {
		field := "expires_at"
		if c.Name == "pair" {
			field = "node_id"
		}
		if len(reply.Result) != 2 || reply.Result[field] == nil || reply.Result["scopes"] == nil {
			return AdminResponse{}, protocol.ErrRequest
		}
		raw, err := json.Marshal(reply.Result)
		if err != nil {
			return AdminResponse{}, protocol.ErrRequest
		}
		obj, err := protocol.ParseStrictJSON(raw, protocol.MaxControl)
		if err != nil {
			return AdminResponse{}, err
		}
		scopes, ok := obj["scopes"].([]any)
		if !ok || len(scopes) == 0 {
			return AdminResponse{}, protocol.ErrRequest
		}
		for _, scope := range scopes {
			switch scope {
			case "readonly", "exec", "sync", "gui.input", "gui.inspect", "tunnel":
			default:
				return AdminResponse{}, protocol.ErrRequest
			}
		}
		if c.Name == "pair" {
			node, _ := obj["node_id"].(string)
			if !protocol.ValidFingerprint(node) {
				return AdminResponse{}, protocol.ErrRequest
			}
		} else {
			switch v := obj["expires_at"].(type) {
			case json.Number:
				if _, err := v.Int64(); err != nil {
					return AdminResponse{}, protocol.ErrRequest
				}
			case string:
				if _, err := time.Parse("2006-01-02T15:04:05.000Z", v); err != nil {
					return AdminResponse{}, protocol.ErrRequest
				}
			default:
				return AdminResponse{}, protocol.ErrRequest
			}
		}
		reply.Result = obj
	}
	return reply, nil
}

// The admin backend owns full URI parsing, endpoint checks and pin validation.
// Before displaying or handing off the line, reject terminal controls and fragments.
func validURI(uri []byte) bool {
	return len(uri) <= MaxPairURIBytes && len(uri) > len("octact://pair?") &&
		bytes.HasPrefix(uri, []byte("octact://pair?")) &&
		utf8.Valid(uri) && !bytes.ContainsRune(uri, utf8.RuneError) &&
		!bytes.ContainsAny(uri, " #") && bytes.IndexFunc(uri, unicode.IsControl) < 0
}

func (o Options) show(ctx context.Context, ev RevealEvent, id string) error {
	timeout := o.RevealTimeout
	if timeout <= 0 || timeout > DefaultRevealTimeout {
		timeout = DefaultRevealTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if ev.RequestID != id || ev.Shown == nil || !validURI(ev.URI) {
		return protocol.ErrRequest
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !o.TTY.IsExclusiveTTY() {
		return ErrUnavailable
	}
	if err := o.TTY.RevealSecret(ctx, ev.URI); err != nil {
		return err
	}
	clear(ev.URI)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ev.Shown(ctx, id); err != nil {
		return err
	}
	return ctx.Err()
}

func (o Options) fail(asJSON bool, id string, err error) int {
	env, exit := protocol.FailureEnvelope(err, id)
	return o.emit(asJSON, env, exit)
}

func (o Options) emit(asJSON bool, env protocol.Object, exit int) int {
	if !asJSON {
		if id, ok := env["request_id"]; ok {
			if _, err := fmt.Fprintln(o.Stderr, "request_id", id); err != nil {
				return 50
			}
		}
		if obj, ok := env["error"].(protocol.Object); ok {
			code, _ := protocol.ErrorCode(obj)
			if _, err := fmt.Fprintln(o.Stderr, code); err != nil {
				return 50
			}
			return exit
		}
		env = env["result"].(protocol.Object)
	}
	if writeLine(o.Stdout, env) != nil {
		return 50
	}
	return exit
}

func writeLine(w io.Writer, v protocol.Object) error {
	data, err := json.Marshal(v)
	if err != nil {
		return protocol.ErrEncoding
	}
	if n, err := w.Write(append(data, '\n')); err != nil || n != len(data)+1 {
		return ErrIO
	}
	return nil
}
