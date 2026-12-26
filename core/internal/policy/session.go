package policy

import (
	"context"
	"net/netip"
	"path"
	"slices"
	"strings"

	"octact/core/internal/protocol"
)

const ErrCommand protocol.Code = "ERR_COMMAND_DENIED"

// Fence is implemented by latch.Latch. The generation is the ticket from
// admission, never refreshed in response to a failed check.
type Fence interface {
	Admit(uint64) error
	Watch(uint64) (<-chan struct{}, error)
}

// Binding comes from the authenticated runtime. The lifetime context
// follows the control connection. Close OwnerDone on local logout or
// stdio exit and Revoked on grant invalidation. Never reuse these channels.
type Binding struct {
	Subject, Target, Control string
	Grant, Ticket            uint64
	Authority                Authority
	OwnerDone, Revoked       <-chan struct{}
	// Consume atomically consumes a fresh runtime admission for these exact
	// request bytes, bound to this principal and grant. Only the holder of
	// a durable ledger ticket may dispatch. Duplicate replies stay upstream.
	Consume func(context.Context, []byte) error
}

// Each authenticated owner/control/grant tuple has one unique Session.
// Never reconstruct it from request fields, or reuse it after reconnect.
type Session struct {
	binding  Binding
	store    *Store
	state    *state
	fence    Fence
	lifetime context.Context
	stop     <-chan struct{}
}

func (s *Store) Bind(lifetime context.Context, f Fence, b Binding) (*Session, error) {
	a := &b.Authority
	if lifetime == nil || lifetime.Done() == nil || f == nil || b.Subject == "" || b.Target == "" || b.Control == "" || b.Grant == 0 || b.OwnerDone == nil || b.Revoked == nil || a.Direction == Outbound && b.Target != a.BoundAlias {
		return nil, ErrScope
	}
	a.LocalACL = slices.Clone(a.LocalACL)
	a.InboundGrant = slices.Clone(a.InboundGrant)
	stop, err := f.Watch(b.Ticket)
	if err != nil {
		return nil, err
	}
	sess := &Session{b, s, s.current.Load(), f, lifetime, stop}
	if err = sess.Check("node.status", ""); err != nil {
		return nil, err
	}
	return sess, nil
}

func (s *Session) Subject() string { return s.binding.Subject }

func (s *Session) Outbound() bool { return s.binding.Authority.Direction == Outbound }

func (s *Session) Local() bool                { return s.binding.Authority.Direction == Local }
func (s *Session) OwnerDone() <-chan struct{} { return s.binding.OwnerDone }
func (s *Session) Revoked() <-chan struct{}   { return s.binding.Revoked }

func (s *Session) Signals() (<-chan struct{}, <-chan struct{}, <-chan struct{}) {
	return s.lifetime.Done(), s.stop, s.state.changed
}

func (s *Session) Active() error {
	if s == nil || s.fence == nil || s.lifetime.Err() != nil {
		return ErrUnavailable
	}
	select {
	case <-s.binding.Revoked:
		return ErrRevoked
	case <-s.binding.OwnerDone:
		return ErrUnavailable
	default:
	}
	if err := s.fence.Admit(s.binding.Ticket); err != nil {
		return err
	}
	if s.state == nil || s.store.current.Load() != s.state {
		return ErrRevoked
	}
	return nil
}

func (s *Session) Check(method, endpoint string) error {
	if err := s.Active(); err != nil {
		return err
	}
	if s.Outbound() && method != "node.status" && !strings.HasPrefix(method, "tunnel.") {
		return ErrScope
	}
	if err := check(s.state, s.binding.Authority, Call{Method: method, Endpoint: endpoint, Alias: s.binding.Authority.BoundAlias}, false, true); err != nil {
		return err
	}
	c := s.state.snapshot.config
	if strings.HasPrefix(method, "pty.") && !c.Exec.PTY {
		return ErrCommand
	}
	if method == "tunnel.open" {
		ep, err := netip.ParseAddrPort(endpoint)
		if err != nil || !validAddress(endpoint) {
			return ErrTarget
		}
		ip := ep.Addr().Unmap()
		own := netip.MustParseAddrPort(c.Server.Listen)
		if ip == netip.MustParseAddr("fd00:ec2::254") || ip == own.Addr().Unmap() && ep.Port() == own.Port() {
			return ErrTarget
		}
	}
	return nil
}

// Admit requires a one-use write admission even for a local operation.
// Only a schema-checked operation may be supplied by the provider.
func (s *Session) Admit(ctx context.Context, op protocol.Operation, endpoint string, raw []byte) error {
	if err := s.Check(op.Method, endpoint); err != nil {
		return err
	}
	if err := protocol.ContextError(ctx.Err()); err != nil {
		return err
	}
	if op.RequestID != "" {
		if s.binding.Consume == nil {
			return ErrUnavailable
		}
		if err := s.binding.Consume(ctx, raw); err != nil {
			if code, ok := err.(protocol.Code); ok {
				return code
			}
			return ErrUnavailable
		}
		if err := protocol.ContextError(ctx.Err()); err != nil {
			return err
		}
		return s.Active()
	}
	return nil
}

// Command accepts only schema-validated argv. The platform still verifies
// the actual file and isolated identity immediately before creation.
func (s *Session) Command(method string, argv []string) error {
	if err := s.Check(method, ""); err != nil {
		return err
	}
	if method != "process.launch" && method != "pty.open" || len(argv) == 0 {
		return ErrCommand
	}
	snap := s.state.snapshot
	if !slices.Contains(snap.config.Exec.Programs, argv[0]) {
		return ErrCommand
	}
	for _, v := range argv {
		if strings.IndexByte(v, 0) >= 0 {
			return ErrCommand
		}
	}
	if !snap.config.Exec.Shell {
		name := strings.ToLower(path.Base(strings.ReplaceAll(argv[0], "\\", "/")))
		switch strings.TrimSuffix(name, ".exe") {
		case "sh", "bash", "dash", "ksh", "zsh", "fish", "cmd", "powershell", "pwsh":
			return ErrCommand
		}
	}
	line := strings.Join(argv, " ")
	for _, re := range snap.denied {
		if re.MatchString(line) {
			return ErrCommand
		}
	}
	return nil
}
