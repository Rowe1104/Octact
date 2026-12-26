package guiprov

import (
	"context"
	"encoding/json"
	"time"

	p "octact/core/internal/protocol"
	"octact/core/ports"
)

type InteractivePolicy struct{ Exec, Inspect, Allow bool }
type Launch struct {
	Protocol p.Interactive
	Host     ports.InteractiveHost
	Peer     string
	// Check revalidates authorization, policy epoch, latch and session lease.
	Check func(context.Context) (InteractivePolicy, error)
	// Claim must durably reserve the original v1.1 bytes, including interactive.
	Claim func(context.Context, string, []byte) error
}
type LaunchResult struct {
	Process  ports.ProcessBinding
	Residual bool
}

func (l Launch) Run(ctx context.Context, raw []byte) (out LaunchResult, err error) {
	params, e := l.Protocol.LaunchParams(raw, l.Peer)
	if e != nil {
		return out, e
	}
	if l.Host == nil || l.Check == nil || l.Claim == nil {
		return out, p.Code("ERR_UNAVAILABLE")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.Integer(params["timeout_ms"].(json.Number)))*time.Millisecond)
	defer cancel()
	check := func() (ports.Seat, error) {
		if ctx.Err() != nil {
			return ports.Seat{}, ctx.Err()
		}
		policy, err := l.Check(ctx)
		if err != nil {
			return ports.Seat{}, err
		}
		if !policy.Exec || !policy.Inspect || !policy.Allow {
			return ports.Seat{}, p.Code("ERR_SCOPE_DENIED")
		}
		s, code := l.Host.Inspect(ctx)
		if code != "" {
			return s, p.Code(code)
		}
		if s.Locked {
			return s, p.Code("ERR_DESKTOP_LOCKED")
		}
		if !s.Active || s.Admin || !s.Isolated || s.Account == "" || s.Generation == "" {
			return s, sessionLost
		}
		return s, nil
	}
	seat, e := check()
	if e != nil {
		return out, e
	}
	id := params["request_id"].(string)
	if e = l.Claim(ctx, id, raw); e != nil {
		return out, e
	}
	a := params["payload"].(p.Object)
	cwd, _ := a["cwd"].(string)
	var argv []string
	for _, v := range a["argv"].([]any) {
		argv = append(argv, v.(string))
	}
	image, code := l.Host.ApprovedImage(ctx, argv, cwd)
	if code != "" || image == "" {
		return out, p.Code("ERR_COMMAND_DENIED")
	}
	if !l.Host.Confirm(ctx, seat, image, argv, cwd) {
		return out, p.Code("ERR_OS_PERMISSION_REQUIRED")
	}
	recheck := func() error {
		s, e := check()
		if e != nil {
			return e
		}
		if s != seat {
			return sessionLost
		}
		pin, code := l.Host.ApprovedImage(ctx, argv, cwd)
		if code != "" || pin != image {
			return p.Code("ERR_COMMAND_DENIED")
		}
		return nil
	}
	if e = recheck(); e != nil {
		return out, e
	}
	process, code := l.Host.StartManaged(ctx, seat, image, argv, cwd, id)
	if process == nil {
		if code != "" {
			return out, p.Code(code)
		}
		return out, p.Code("ERR_UNAVAILABLE")
	}
	defer func() {
		if err != nil {
			cleanup, end := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer end()
			out.Residual = !process.TerminateAndVerify(cleanup)
		}
	}()
	out.Process = process.Binding()
	b := out.Process
	if code != "" {
		return out, p.Code(code)
	}
	if b.PID <= 0 || b.ID == "" || b.Generation != seat.Generation || b.Account != seat.Account || b.Image != image {
		return out, sessionLost
	}
	for {
		if e = recheck(); e != nil {
			return out, e
		}
		owner, code := process.VisibleOwner(ctx)
		if code == "" {
			if b != owner || process.Binding() != b {
				return out, sessionLost
			}
			return out, recheck()
		}
		if code != "ERR_WINDOW_NOT_FOUND" {
			return out, p.Code(code)
		}
		select {
		case <-ctx.Done():
			return out, missing
		case <-time.After(100 * time.Millisecond):
		}
	}
}
