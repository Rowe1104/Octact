// Package execprov implements exec.run after runtime admission. It neither
// owns the durable request ledger nor retries a failed/uncertain start.
package execprov

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"octact/core/internal/latch"
	"octact/core/internal/pathguard"
	"octact/core/internal/policy"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

const (
	method               = "exec.run"
	denied protocol.Code = "ERR_COMMAND_DENIED"
)

type Provider struct {
	Latch      *latch.Latch
	Generation uint64
	Lease      policy.Lease
	Guard      *pathguard.Guard
	Executor   ports.Executor
	DefaultDir string
	Shells     map[string]string // local interpreter bindings, never supplied by the peer
	Encoding   string
	// Claim is a mandatory single-use runtime gate. Check the exact admitted
	// request against the durable reservation, audit and isolated identity
	// (including ACLs on program and ancestors). Return a safe v1 error on
	// failure. A successful claim is consumed even if spawn later fails.
	Claim func(ctx context.Context, requestID string, raw []byte, program string) error
}

type Result struct {
	ExitCode  int64  `json:"exit_code"`
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	Truncated bool   `json:"truncated"`
}

func (p Provider) check(ctx context.Context) (*policy.Snapshot, error) {
	if p.Latch == nil {
		return nil, policy.ErrUnavailable
	}
	if err := p.Latch.Admit(p.Generation); err != nil {
		return nil, err
	}
	snap, err := p.Lease.Check(method)
	if err != nil {
		return nil, err
	}
	return snap, protocol.ContextError(ctx.Err())
}

func (p Provider) command(payload protocol.Object) (ports.Command, string, error) {
	c := ports.Command{Dir: p.DefaultDir, Env: []string{"LANG=C.UTF-8", "LC_ALL=C.UTF-8"}}
	var text string
	if argv, ok := payload["argv"].([]any); ok {
		for _, arg := range argv {
			c.Argv = append(c.Argv, arg.(string))
		}
		text = strings.Join(c.Argv, " ")
	} else {
		shell := payload["shell"].(string)
		program := p.Shells[shell]
		if program == "" {
			return c, "", denied
		}
		text = payload["script"].(string)
		switch shell {
		case "cmd":
			c.Argv = []string{program, "/d", "/s", "/c", text}
			c.CmdScript = true
		case "pwsh":
			c.Argv = []string{program, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", text}
		case "sh":
			c.Argv = []string{program, "-c", text}
		default:
			return c, "", denied
		}
	}
	if strings.ContainsRune(text, 0) {
		return c, "", protocol.ErrParams
	}
	return c, text, nil
}

func (p Provider) Run(ctx context.Context, raw []byte) (Result, error) {
	start := time.Now()
	if len(raw) > protocol.MaxControl {
		return Result{}, protocol.ErrLimit
	}
	raw = slices.Clone(raw)
	payload, timeout, id, err := protocol.ProviderParams(raw, method)
	if err != nil {
		return Result{}, err
	}
	snap, err := p.check(ctx)
	if err != nil {
		return Result{}, err
	}
	c, text, err := p.command(payload)
	if err != nil {
		return Result{}, err
	}
	// An interpreter explicitly bound by the administrator is still a
	// shell when invoked via argv.
	shell := payload["shell"] != nil
	for _, interpreter := range p.Shells {
		if interpreter == c.Argv[0] {
			shell = true
			break
		}
	}
	sec, limit, ok := snap.Execution(c.Argv[0], text, shell)
	if !ok {
		return Result{}, denied
	}
	ctx, cancel := context.WithDeadline(ctx, start.Add(min(timeout, time.Duration(sec)*time.Second)))
	defer cancel()
	if p.Executor == nil || p.Claim == nil {
		return Result{}, policy.ErrUnavailable
	}
	ctx, stop := p.Lease.Watch(ctx, method, func() error { return p.Latch.Admit(p.Generation) })
	defer stop()
	var pin *pathguard.Pin
	if dir, ok := payload["cwd"].(string); ok {
		roots, globs := snap.ReadPaths()
		pin, err = p.Guard.PinRead(dir, roots, globs, true)
		if err != nil {
			return Result{}, err
		}
		defer pin.Close()
		c.Dir, c.DirID = dir, pin.ID()
	} else if c.Dir == "" {
		return Result{}, policy.ErrUnavailable
	}
	budget := &output{left: limit, check: func() error { _, err := p.check(ctx); return err }}
	stdout, err := protocol.NewTextDecoder(p.Encoding)
	if err != nil {
		return Result{}, err
	}
	stderr, _ := protocol.NewTextDecoder(p.Encoding)
	out, e := &sink{budget: budget, decoder: stdout}, &sink{budget: budget, decoder: stderr}
	c.Stdout, c.Stderr = out, e
	c.BeforeStart = func() error {
		if _, err := p.check(ctx); err != nil {
			return err
		}
		if pin != nil && pin.Recheck() != nil {
			return pathguard.Denied
		}
		_, err := p.check(ctx)
		return err
	}
	if err = c.BeforeStart(); err != nil {
		return Result{}, err
	}
	if err = p.Claim(ctx, id, raw, c.Argv[0]); err != nil {
		if _, cause := p.check(ctx); cause != nil {
			return Result{}, cause
		}
		return Result{}, safe(err)
	}
	if err = c.BeforeStart(); err != nil {
		return Result{}, err
	}
	code, err := p.Executor.Execute(ctx, c)
	if _, cause := p.check(ctx); cause != nil {
		return Result{}, cause
	}
	if err != nil {
		return Result{}, safe(err)
	}
	out.accept(nil, true)
	e.accept(nil, true)
	if budget.gate != nil {
		return Result{}, budget.gate
	}
	if budget.invalid {
		return Result{}, protocol.ErrEncoding
	}
	r := Result{code, out.buf.String(), e.buf.String(), budget.truncated}
	r.fit()
	if _, err = p.check(ctx); err != nil {
		return Result{}, err
	}
	return r, nil
}

func safe(err error) error {
	var code protocol.Code
	switch {
	case errors.Is(err, ports.ErrProgram):
		return denied
	case errors.Is(err, ports.ErrIsolation):
		return policy.ErrUnavailable
	case errors.As(err, &code):
		if _, ok := code.Number(); ok {
			return code
		}
	}
	return protocol.Code("ERR_IO")
}

// Keep validating both pipes even after truncation. A decoding failure is
// reported only after drain, so a producer cannot block on a full pipe.
type output struct {
	sync.Mutex
	check              func() error
	gate               error
	left               int
	truncated, invalid bool
}
type sink struct {
	budget  *output
	decoder *protocol.TextDecoder
	buf     strings.Builder
}

func (s *sink) Write(b []byte) (int, error) { s.accept(b, false); return len(b), nil }

func (s *sink) accept(b []byte, final bool) {
	q := s.budget
	q.Lock()
	defer q.Unlock()
	if q.invalid || q.gate != nil {
		return
	}
	if q.gate = q.check(); q.gate != nil {
		return
	}
	text, err := s.decoder.Push(b, final)
	if err != nil {
		q.invalid = true
		return
	}
	if q.truncated {
		return
	}
	if len(text) > q.left {
		end := q.left
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end]
		q.truncated = true
	}
	s.buf.Write(text)
	q.left -= len(text)
	if q.left == 0 {
		q.truncated = true
	}
}

func (r *Result) fit() {
	b, _ := json.Marshal(r)
	if len(b) <= protocol.ResultBudget {
		return
	}
	r.Truncated = true
	// Reserve fixed JSON fields, then keep whole characters in stdout
	// followed by stderr. json.Marshal includes HTML and control escapes.
	left := protocol.ResultBudget - 96
	clip := func(s string) string {
		for i, ch := range s {
			n := utf8.RuneLen(ch)
			switch ch {
			case '\\', '"', '\b', '\t', '\n', '\f', '\r':
				n = 2
			case '<', '>', '&', '\u2028', '\u2029':
				n = 6
			default:
				if ch < 32 {
					n = 6
				}
			}
			if n > left {
				left = 0
				return s[:i]
			}
			left -= n
		}
		return s
	}
	r.Stdout = clip(r.Stdout)
	r.Stderr = clip(r.Stderr)
}
