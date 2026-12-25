package ipc

import (
	"octact/core/internal/protocol"
	"octact/core/ports"
)

// Role identifies the authenticated peer role in channel-0 hello.
type Role string

const (
	RoleCLI     Role = "cli"
	RoleMCP     Role = "mcp"
	RoleDesktop Role = "desktop"
	RoleDaemon  Role = "daemon"
	RoleAgent   Role = "agent"
	RoleGUI     Role = "gui"
)

// Valid reports whether r is one of the six documented local IPC roles.
func (r Role) Valid() bool {
	switch r {
	case RoleCLI, RoleMCP, RoleDesktop, RoleDaemon, RoleAgent, RoleGUI:
		return true
	default:
		return false
	}
}

// LinkKind identifies whether a connection is A (client<->daemon),
// B (Session 0 service<->agent), or C (runtime/agent<->GUI helper).
type LinkKind string

const (
	LinkA LinkKind = "A"
	LinkB LinkKind = "B"
	LinkC LinkKind = "C"
)

// SessionState is carried on channel 0 {op:"state",generation,state} for B/C links.
type SessionState string

const (
	StateReady  SessionState = "ready"
	StateLocked SessionState = "locked"
	StateGone   SessionState = "gone"
	StatePaused SessionState = "paused"
)

func (s SessionState) Valid() bool {
	switch s {
	case StateReady, StateLocked, StateGone, StatePaused:
		return true
	default:
		return false
	}
}

// NoticeState is pushed on the watch channel for Phase 1 safety indicator.
type NoticeState string

const (
	NoticeIdle       NoticeState = "idle"
	NoticeControlled NoticeState = "controlled"
	NoticePaused     NoticeState = "paused"
)

func (s NoticeState) Valid() bool {
	switch s {
	case NoticeIdle, NoticeControlled, NoticePaused:
		return true
	default:
		return false
	}
}

// HelloMessage represents channel-0 {op:"hello",v:1,instance,role,generation,nonce}.
type HelloMessage struct {
	Version    uint64
	Instance   string
	Role       Role
	Generation uint64
	Nonce      string
}

func EncodeHello(h HelloMessage) ([]byte, error) {
	if h.Version != 1 {
		return nil, protocol.ErrVersion
	}
	if !ports.ValidInstanceID(h.Instance) || !h.Role.Valid() || !ValidNonce(h.Nonce) {
		return nil, protocol.ErrRequest
	}
	return EncodeJSONObject(protocol.Object{
		"op":         "hello",
		"v":          h.Version,
		"instance":   h.Instance,
		"role":       string(h.Role),
		"generation": h.Generation,
		"nonce":      h.Nonce,
	})
}

func DecodeHello(raw []byte) (HelloMessage, error) {
	obj, err := ParseJSONObject(raw)
	if err != nil {
		return HelloMessage{}, err
	}
	if obj["op"] != "hello" {
		return HelloMessage{}, protocol.ErrRequest
	}
	if !exact(obj, "op", "v", "instance", "role", "generation", "nonce") {
		return HelloMessage{}, protocol.ErrRequest
	}
	ver, ok := parseExactUint64(obj["v"])
	if !ok {
		return HelloMessage{}, protocol.ErrRequest
	}
	if ver != 1 {
		return HelloMessage{}, protocol.ErrVersion
	}
	inst, ok := obj["instance"].(string)
	if !ok || !ports.ValidInstanceID(inst) {
		return HelloMessage{}, protocol.ErrRequest
	}
	roleStr, ok := obj["role"].(string)
	role := Role(roleStr)
	if !ok || !role.Valid() {
		return HelloMessage{}, protocol.ErrRequest
	}
	gen, ok := parseExactUint64(obj["generation"])
	if !ok {
		return HelloMessage{}, protocol.ErrRequest
	}
	nonce, ok := obj["nonce"].(string)
	if !ok || !ValidNonce(nonce) {
		return HelloMessage{}, protocol.ErrRequest
	}
	return HelloMessage{
		Version:    ver,
		Instance:   inst,
		Role:       role,
		Generation: gen,
		Nonce:      nonce,
	}, nil
}

// AllowedClientRoles returns the permitted client roles for a local A-link endpoint.
func AllowedClientRoles(ep ports.IPCEndpoint) []Role {
	switch ep {
	case ports.EndpointAPI:
		return []Role{RoleCLI, RoleMCP, RoleDesktop}
	case ports.EndpointAdmin:
		return []Role{RoleCLI, RoleDesktop}
	case ports.EndpointStop:
		return []Role{RoleCLI, RoleDesktop, RoleGUI, RoleAgent}
	default:
		return nil
	}
}
