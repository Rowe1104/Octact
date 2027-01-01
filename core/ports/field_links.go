//go:build octact_native && octact_ice_lab

package ports

import "net/netip"

// FieldLink is one address in a fresh, complete P3 interface snapshot. Keep
// inactive addresses too: a peer cannot be any address of this machine.
type FieldLink struct {
	Prefix           netip.Prefix
	Active, Loopback bool
	Index            int
}

type FieldSnapshot func() ([]FieldLink, error)
