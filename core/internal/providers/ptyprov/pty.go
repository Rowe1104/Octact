// Package ptyprov provides non-consuming UTF-8 reads over native terminals.
package ptyprov

import (
	"context"
	"errors"
	"sync"
	"time"

	"octact/core/internal/latch"
	"octact/core/internal/policy"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

type Provider struct {
	host  ports.Terminals
	dir   string
	terms latch.Leases[*terminal]
}

func New(host ports.Terminals, dir string, alarm func(string)) *Provider {
	return &Provider{host, dir, latch.Leases[*terminal]{Max: 4, Idle: 5 * time.Minute, Lifetime: time.Hour, Alarm: alarm}}
}

type terminal struct {
	host    ports.Terminal
	stop    func() error
	output  ring
	drained chan struct{}
	writer  chan struct{}
}

// Keep the ring available after native EOF until the lease expires.
func (t *terminal) Exited() <-chan struct{} { return nil }

func (t *terminal) Close() error {
	stop := t.stop()
	closeErr := t.host.Close()
	select {
	case <-t.drained:
	case <-time.After(5 * time.Second):
		return policy.ErrUnavailable
	}
	return errors.Join(stop, closeErr)
}

func size(op protocol.Operation) ports.Size {
	return ports.Size{Rows: op.Int("rows"), Cols: op.Int("cols")}
}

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
	case "pty.open":
		args := op.Argv()
		if err = s.Command(op.Method, args); err != nil {
			return nil, err
		}
		if p.host == nil || p.dir == "" {
			return nil, policy.ErrUnavailable
		}
		l, err := p.terms.Open(ctx, s, func(l *latch.Lease[*terminal]) (*terminal, error) {
			check := func() error {
				if err := protocol.ContextError(ctx.Err()); err != nil {
					return err
				}
				return l.Check(false)
			}
			h, err := p.host.OpenTerminal(ports.ManagedCommand{Argv: args, Dir: p.dir, Check: check}, size(op))
			if err != nil {
				if errors.Is(err, ports.ErrProgram) {
					return nil, policy.ErrCommand
				}
				if e := check(); e != nil {
					return nil, e
				}
				return nil, policy.ErrUnavailable
			}
			birth := h.Birth()
			t := &terminal{host: h, stop: sync.OnceValue(func() error { return h.Stop(birth) }), drained: make(chan struct{}), writer: make(chan struct{}, 1)}
			t.output.changed = make(chan struct{})
			go t.pump()
			// A dead leader may leave descendants holding the slave. Reap them
			// immediately while retaining buffered output for the final read.
			go func() {
				select {
				case <-l.Context().Done():
				case <-h.Done():
					if t.stop() != nil {
						l.Close()
					}
				}
			}()
			return t, nil
		})
		if err != nil {
			return nil, err
		}
		return protocol.Object{"pty_id": l.ID}, nil
	case "pty.read", "pty.write", "pty.resize", "pty.close":
	default:
		return nil, protocol.ErrMethod
	}
	l, err := p.terms.Lookup(s, op.Payload["pty_id"].(string))
	if err != nil {
		return nil, err
	}
	t := l.Value
	switch op.Method {
	case "pty.read":
		for {
			if err = l.Check(false); err != nil {
				return nil, err
			}
			result, changed, err := t.output.read(op.Int("offset"), op.Int("max_bytes"))
			if err != nil {
				return nil, err
			}
			if changed == nil {
				if err = l.Check(true); err != nil {
					return nil, err
				}
				return result, nil
			}
			select {
			case <-ctx.Done():
				return nil, protocol.ContextError(ctx.Err())
			case <-l.Context().Done():
				return nil, policy.ErrUnavailable
			case <-changed:
			}
		}
	case "pty.close":
		if err = l.CloseContext(ctx); err != nil {
			return nil, err
		}
		return protocol.Object{"ok": true}, nil
	}
	t.output.mu.Lock()
	failed := t.output.err
	t.output.mu.Unlock()
	if failed != nil {
		return nil, failed
	}
	select {
	case t.writer <- struct{}{}:
	default:
		return nil, protocol.Code("ERR_BUSY")
	}
	defer func() { <-t.writer }()
	if err = l.Check(true); err != nil {
		return nil, err
	}
	select {
	case <-t.host.Done():
		return nil, policy.ErrUnavailable
	default:
	}
	// Shutdown also interrupts a blocked synchronous native pipe write.
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	if op.Method == "pty.resize" {
		err = t.host.Resize(size(op))
	} else {
		data := []byte(op.Payload["text"].(string))
		var n int
		n, err = t.host.Write(data)
		if err == nil && n == len(data) && ctx.Err() == nil && l.Check(false) == nil {
			return protocol.Object{"written_bytes": n}, nil
		}
		if err == nil {
			err = policy.ErrUnavailable
		}
	}
	if ctx.Err() != nil {
		return nil, protocol.ContextError(ctx.Err())
	}
	if err != nil {
		return nil, protocol.Code("ERR_IO")
	}
	return protocol.Object{"ok": true}, nil
}

func (p *Provider) Wait() { p.terms.Wait() }
