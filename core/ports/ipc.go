package ports

import (
	"context"
	"io"
)

// IPCEndpoint identifies one of the three physically separated local A-link endpoints.
type IPCEndpoint string

const (
	EndpointAPI   IPCEndpoint = "api"
	EndpointAdmin IPCEndpoint = "admin"
	EndpointStop  IPCEndpoint = "stop"
)

// Valid reports whether e is a recognized local IPC endpoint.
func (e IPCEndpoint) Valid() bool {
	return e == EndpointAPI || e == EndpointAdmin || e == EndpointStop
}

// ValidInstanceID reports whether id is a 128-bit lowercase hexadecimal instance ID.
func ValidInstanceID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// PeerIdentity holds OS-verified local caller or server identity.
// Never populate Verified from wire-supplied fields.
type PeerIdentity struct {
	AccountID string // Windows SID string or Unix decimal UID string
	PID       int    // Kernel-verified PID when available
	SessionID uint32 // Kernel-verified login session ID when available
	Verified  bool   // True only after OS-level peer credential verification
}

// IPCConn is an authenticated local byte-stream connection.
type IPCConn interface {
	io.ReadWriteCloser
	Peer() PeerIdentity
	Endpoint() IPCEndpoint
}

// IPCListener accepts OS-authenticated local IPC connections.
type IPCListener interface {
	Accept(ctx context.Context) (IPCConn, error)
	Close() error
	Address() string
}

// InstanceLock represents exclusive ownership of the per-instance startup lock.
type InstanceLock interface {
	Release() error
}

// LocalIPC abstracts OS-specific A-link endpoint creation, peer authentication,
// and single-instance startup arbitration.
type LocalIPC interface {
	// AcquireLock attempts a non-blocking acquisition of the per-instance lock.
	// won is true only for the single startup winner.
	AcquireLock(instance string) (lock InstanceLock, won bool, err error)

	// Listen creates a secured local endpoint (api, admin, or stop).
	Listen(instance string, endpoint IPCEndpoint) (IPCListener, error)

	// Dial connects to an existing local endpoint and verifies the server identity.
	Dial(ctx context.Context, instance string, endpoint IPCEndpoint) (IPCConn, error)

	// CurrentIdentity reports the current process's OS-verified identity.
	CurrentIdentity() (PeerIdentity, error)
}

// IndicatorCreds binds a Phase 1 native safety indicator connection to its
// private registration parameters. LaunchNonce is never passed via argv or env.
type IndicatorCreds struct {
	Instance       string
	SessionID      uint32
	Generation     uint64
	LaunchNonce    string
	ExpectedBinary string
	PID            int
}

// NativeIndicatorVerifier validates OS-level properties of a native indicator
// connection without requiring WebView or GUI input engines.
type NativeIndicatorVerifier interface {
	VerifyIndicatorPeer(peer PeerIdentity, creds IndicatorCreds) error
}
