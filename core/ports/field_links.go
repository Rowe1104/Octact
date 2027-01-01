//go:build octact_native && octact_ice_lab

package ports

import (
	"context"
	"net/netip"
	"os"
)

// FieldLink is one address in a fresh, complete P3 interface snapshot. Keep
// inactive addresses too: a peer cannot be any address of this machine.
type FieldLink struct {
	Prefix           netip.Prefix
	Active, Loopback bool
	Index            int
}

type FieldSnapshot func() ([]FieldLink, error)

// FieldPlatform is supplied by the standalone command, never by a peer.
type FieldPlatform interface {
	StateFS
	Scratch() (string, error)
	Private(path string, dir bool) error
	Snapshot() FieldSnapshot
	ReadInput(context.Context, *os.File, []byte) (int, error)
	WriteOutput(context.Context, *os.File, []byte) (int, error)
	Overview(dir string) (uint64, uint64, uint64, uint64, error)
}

// CourierPlatform creates a separate exchange folder beside the executable.
type CourierPlatform interface {
	FieldPlatform
	NewExchange() (string, error)
	OpenIncoming(*os.Root, string) (*os.File, error)
}
