//go:build !octact_native

package config

type pairingSlot struct{}

func (*pairingSlot) close(*Store) {}
