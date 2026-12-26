package policy

import (
	"slices"

	"octact/core/internal/protocol"
)

const (
	ErrPaused      protocol.Code = "ERR_REMOTE_PAUSED"
	ErrRevoked     protocol.Code = "ERR_AUTH_REVOKED"
	ErrScope       protocol.Code = "ERR_SCOPE_DENIED"
	ErrTarget      protocol.Code = "ERR_TARGET_DENIED"
	ErrUnavailable protocol.Code = "ERR_UNAVAILABLE"
)

type Direction uint8

const (
	Local Direction = iota + 1
	Inbound
	Outbound
)

// Authority is trusted runtime input, never a wire payload. The caller must
// authenticate the instance, session and current grant first. BoundAlias is
// supplied only after verifying the outbound ACL binding to the peer's full pin.
type Authority struct {
	Direction    Direction
	Generation   uint64 // policy generation captured when resolving this authority
	LocalACL     []string
	InboundGrant []string
	BoundAlias   string
}

// Call projects a validated business request. Alias is set for outbound only.
// Empty Endpoint means the doctor probe was omitted.
type Call struct {
	Method   string
	Alias    string
	Endpoint string
}

// Precheck returns nil only for a successful pure policy precheck. It cannot
// authorize execution. Runtime readiness, independent stop/indicator, audit,
// idempotency, target authorization and OS checks remain mandatory. Recheck
// with the original generation before every action.
func (s *Store) Precheck(a Authority, call Call) error {
	return s.current.Load().precheck(a, call, false)
}

// CheckSync checks the provider scope only. The provider must independently
// enforce the same generation's directory grants and path protections.
func (s *Store) CheckSync(a Authority, write bool) error {
	if a.Direction == Outbound {
		return ErrScope
	}
	method := "sync.manifest"
	if write {
		method = "sync.apply"
	}
	return s.current.Load().precheck(a, Call{Method: method}, true)
}

// FileRules returns detached configuration for building a guard, not authority.
func (s *Store) FileRules() (generation uint64, read, write, globs []string) {
	st := s.current.Load()
	if st == nil || !st.valid || st.paused {
		return
	}
	f := st.snapshot.config.FS
	return st.generation, slices.Clone(f.Read), slices.Clone(f.Write), slices.Clone(f.Globs)
}

// ProviderSnapshot checks the executing side's scopes in the same generation
// as the returned limits. It does not enable dispatch via Precheck.
func (s *Store) ProviderSnapshot(a Authority, method string) (*Snapshot, error) {
	if method != "exec.run" && method != "log.tail" && methodScope(method) != "gui.inspect" && methodScope(method) != "gui.input" {
		return nil, ErrScope
	}
	st := s.current.Load()
	if err := st.precheck(a, Call{Method: method}, true); err != nil {
		return nil, err
	}
	return st.snapshot, nil
}

func (st *state) precheck(a Authority, call Call, provider bool) error {
	return check(st, a, call, provider, false)
}
func check(st *state, a Authority, call Call, provider, session bool) error {
	if st == nil || st.paused || !st.valid {
		return ErrPaused
	}
	if a.Generation != st.generation {
		return ErrRevoked
	}
	c := &st.snapshot.config
	var granted, limit []string
	switch a.Direction {
	case Inbound:
		if !c.Server.Enabled || a.LocalACL != nil || call.Alias != "" || a.BoundAlias != "" {
			return ErrScope
		}
		granted, limit = a.InboundGrant, c.Inbound
	case Local, Outbound:
		if a.InboundGrant != nil {
			return ErrScope
		}
		if a.Direction == Local {
			if call.Alias != "" || a.BoundAlias != "" {
				return ErrTarget
			}
		} else if call.Alias != a.BoundAlias || !slices.Contains(c.Targets, call.Alias) {
			return ErrTarget
		}
		granted, limit = a.LocalACL, c.Local
	default:
		return ErrScope
	}
	if !validScopes(granted) || len(granted) == 0 {
		return ErrScope
	}
	required := methodScope(call.Method)
	if required == "" {
		return ErrUnavailable
	}
	if !slices.Contains(granted, required) || !slices.Contains(limit, required) {
		return ErrScope
	}
	if call.Endpoint != "" && call.Method != "node.doctor" && call.Method != "tunnel.open" {
		return protocol.ErrParams
	}
	if provider && call.Method != "sync.manifest" && call.Method != "sync.apply" {
		if a.Direction != Outbound && (required == "gui.inspect" || required == "gui.input" && c.GUI.Input) {
			return nil
		}
		if a.Direction == Outbound || (call.Method != "exec.run" && call.Method != "log.tail") {
			return ErrScope
		}
		return nil
	}
	switch call.Method {
	case "sync.manifest", "sync.apply":
		if provider {
			return nil
		}
	case "node.status":
		return nil
	case "node.doctor":
		if call.Endpoint != "" && !slices.Contains(c.Doctor.Endpoints, call.Endpoint) {
			return ErrTarget
		}
		return nil
	case "tunnel.open":
		if !slices.Contains(c.Tunnel.Destinations, call.Endpoint) {
			return ErrTarget
		}
	}
	if session {
		switch call.Method {
		case "process.list", "process.launch", "process.kill", "pty.open", "pty.write", "pty.read", "pty.resize", "pty.close", "tunnel.list", "tunnel.close", "tunnel.open":
			return nil
		}
	}
	return ErrUnavailable
}

// All nonempty grants and ceilings already require readonly, and gui.input
// requires gui.inspect on both sides plus the policy switch.
func methodScope(method string) string {
	switch method {
	case "node.status", "node.doctor", "node.request_status", "process.list", "sync.manifest", "log.tail":
		return "readonly"
	case "exec.run", "process.launch", "process.kill", "pty.open", "pty.write", "pty.read", "pty.resize", "pty.close":
		return "exec"
	case "sync.apply":
		return "sync"
	case "gui.windows", "gui.snapshot", "gui.ocr", "gui.capture", "gui.wait":
		return "gui.inspect"
	case "gui.act":
		return "gui.input"
	case "tunnel.open", "tunnel.list", "tunnel.close":
		return "tunnel"
	}
	return ""
}

// CheckRoute authorizes forwarding only. Method-specific restrictions
// (for example, the doctor endpoint list) belong to the executing peer.
func (s *Store) CheckRoute(a Authority, method string) error {
	if a.Direction != Outbound {
		return ErrScope
	}
	st := s.current.Load()
	if err := st.precheck(a, Call{Method: "node.status", Alias: a.BoundAlias}, false); err != nil {
		return err
	}
	scope := methodScope(method)
	if !slices.Contains(a.LocalACL, scope) || !slices.Contains(st.snapshot.config.Local, scope) {
		return ErrScope
	}
	return nil
}

// CheckManaged is only the scope check used before ledger access.
// Session.Admit rechecks the concrete endpoint and consumes admission.
func (s *Store) CheckManaged(a Authority, method string) error {
	if a.Direction == Outbound {
		return ErrScope
	}
	if method == "tunnel.open" {
		method = "tunnel.list"
	}
	return check(s.current.Load(), a, Call{Method: method}, false, true)
}
