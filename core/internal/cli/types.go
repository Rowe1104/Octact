// Package cli implements transport-independent M1.6 CLI syntax parsing,
// backend dispatch, secret-terminal handling, JSON formatting and exit codes.
package cli

import (
	"context"
	"io"
	"time"

	"octact/core/internal/protocol"
)

const (
	DefaultTarget        = "local"
	DefaultTimeoutMS     = 30000
	MaxTimeoutMS         = 300000
	DefaultRevealTimeout = 5 * time.Second
	MaxPairURIBytes      = 2048
)

const (
	ErrTimeout     protocol.Code = "ERR_TIMEOUT"
	ErrUnavailable protocol.Code = "ERR_UNAVAILABLE"
	ErrIO          protocol.Code = "ERR_IO"
)

// Backend abstracts the transport/daemon client used by CLI commands.
// Implementations enforce authorization, persist write IDs before sending, and
// handle IPC, TLS, streaming and cancellation. Callbacks run serially and finish before return.
type Backend interface {
	Call(ctx context.Context, req CallRequest) (CallResponse, error)
	Hosts(ctx context.Context) ([]HostInfo, error)
	Admin(ctx context.Context, req AdminRequest) (AdminResponse, error)
	Pause(ctx context.Context, req PauseRequest) (AdminResponse, error)
	SyncApply(ctx context.Context, req SyncApplyRequest) (CallResponse, error)
	LogFollow(ctx context.Context, req LogFollowRequest, onLine func(line string) error) (CallResponse, error)
}

// SecretTTY abstracts an exclusive controlling terminal for no-echo secret input
// and one-time secret display (invite URI). Implementations must honor ctx and never
// retain buffers. Redirected pipes/files must report
// IsExclusiveTTY() == false.
type SecretTTY interface {
	IsExclusiveTTY() bool
	ReadSecretLine(ctx context.Context, prompt string) ([]byte, error)
	RevealSecret(ctx context.Context, secret []byte) error
}

// Options configures CLI execution with explicit injected I/O, backend and clock.
type Options struct {
	Backend       Backend
	Integrate     func(context.Context, string, string) (protocol.Object, error)
	TTY           SecretTTY
	Stdin         io.Reader
	Stdout        io.Writer
	Stderr        io.Writer
	Now           func() time.Time
	RevealTimeout time.Duration
	RunMCP        func(ctx context.Context) error
}

type HostInfo = protocol.HostInfo
type CallRequest = protocol.Invocation
type CallResponse = protocol.Reply
type AdminResponse = protocol.Reply
type SyncApplyRequest = protocol.Delta

// RevealEvent represents the one-time kind=1 secret display frame for invite.
// The CLI clears URI bytes after displaying on SecretTTY.
type RevealEvent struct {
	RequestID string
	URI       []byte
	Shown     func(context.Context, string) error
}

// AdminRequest carries a validated local-only admin command over the admin IPC.
type AdminRequest struct {
	RequestID string
	Verb      string
	Action    string
	Args      protocol.Object
	// Admin invokes OnReveal synchronously on the authenticated admin channel.
	// Shown writes {op:"shown",request_id} on that same channel before returning.
	OnReveal func(ctx context.Context, ev RevealEvent) error
}

// PauseRequest targets the dedicated stop channel without a wire request_id.
// CorrelationID is a local UUIDv7 generated solely for the CLI's local output.
type PauseRequest struct {
	CorrelationID string
}

// LogFollowRequest triggers log.tail with an entry-managed stream.
type LogFollowRequest struct {
	Target    string
	TimeoutMS int
	Payload   protocol.Object
}

// ExitCode maps any v1 error code to its documented CLI exit status.
// Unknown codes fall back to 50.
func ExitCode(code protocol.Code) int {
	if exit, ok := code.ExitStatus(); ok {
		return exit
	}
	return 50
}
