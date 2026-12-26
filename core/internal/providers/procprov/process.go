// Package procprov manages only processes created by this provider.
package procprov

import (
	"context"
	"errors"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"octact/core/internal/latch"
	"octact/core/internal/policy"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

type Provider struct {
	host ports.Processes
	dir  string
	jobs latch.Leases[*job]
}

func New(host ports.Processes, dir string, alarm func(string)) *Provider {
	return &Provider{host, dir, latch.Leases[*job]{Max: 8, Lifetime: time.Hour, Alarm: alarm}}
}

type job struct {
	process ports.Process
	birth   ports.Birth
	name    string
}

func (j *job) Exited() <-chan struct{} { return j.process.Done() }

func (j *job) Close() error { return j.process.Stop(j.birth) }

// Run receives a full v1 request after runtime admission and reservation
// of the write request_id. Only the provisioned cwd is accepted in v1.
func (p *Provider) Run(ctx context.Context, s *policy.Session, raw []byte) (protocol.Object, error) {
	op, err := protocol.ParseOperation(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, op.Timeout)
	defer cancel()
	if err = s.Admit(ctx, op, "", raw); err != nil {
		return nil, err
	}
	if err = protocol.ContextError(ctx.Err()); err != nil {
		return nil, err
	}
	switch op.Method {
	case "process.launch":
		args := op.Argv()
		if err = s.Command(op.Method, args); err != nil {
			return nil, err
		}
		if cwd, ok := op.Payload["cwd"]; ok && cwd != p.dir {
			return nil, protocol.Code("ERR_POLICY_PATH_DENIED")
		}
		if p.dir == "" || p.host == nil {
			return nil, policy.ErrUnavailable
		}
		name := path.Base(strings.ReplaceAll(args[0], "\\", "/"))
		if utf8.RuneCountInString(name) > 128 {
			return nil, protocol.ErrLimit
		}
		l, err := p.jobs.Open(ctx, s, func(l *latch.Lease[*job]) (*job, error) {
			check := func() error {
				if err := protocol.ContextError(ctx.Err()); err != nil {
					return err
				}
				return l.Check(false)
			}
			h, err := p.host.Start(ports.ManagedCommand{Argv: args, Dir: p.dir, Check: check})
			if err != nil {
				if errors.Is(err, ports.ErrProgram) {
					return nil, policy.ErrCommand
				}
				if e := check(); e != nil {
					return nil, e
				}
				return nil, policy.ErrUnavailable
			}
			b := h.Birth()
			if b.Started == 0 || b.PID < 1 || b.PID > 2147483647 {
				if h.Stop(b) != nil {
					p.jobs.Alarm(l.ID)
				}
				return nil, policy.ErrUnavailable
			}
			return &job{h, b, name}, nil
		})
		if err != nil {
			return nil, err
		}
		return protocol.Object{"process_id": l.ID, "pid": l.Value.birth.PID}, nil
	case "process.list":
		items := []protocol.Object{}
		for _, l := range p.jobs.List(s) {
			j := l.Value
			select {
			case <-j.Exited():
				continue
			default:
			}
			items = append(items, protocol.Object{"pid": j.birth.PID, "name": j.name, "elevated": false, "owned": true})
		}
		return protocol.Object{"items": items, "truncated": false}, nil
	case "process.kill":
		l, err := p.jobs.Lookup(s, op.Payload["process_id"].(string))
		if err != nil {
			return nil, err
		}
		if err = l.CloseContext(ctx); err != nil {
			return nil, err
		}
		if err = protocol.ContextError(ctx.Err()); err != nil {
			return nil, err
		}
		return protocol.Object{"ok": true}, nil
	}
	return nil, protocol.ErrMethod
}

func (p *Provider) Wait() { p.jobs.Wait() }
