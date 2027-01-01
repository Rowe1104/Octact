//go:build octact_native

package ports

import "net/netip"

// InviteLinkMonitor is optional. Without a watch the transport takes a
// fresh interface snapshot for each non-loopback datagram.
type InviteLinkMonitor interface {
	WatchInviteLink() (InviteLinkWatch, error)
}

// Generation changes on address and interface updates. Active checks only
// the selected interface and source prefix. Both may race with Close.
type InviteLinkWatch interface {
	Generation() uint64
	Active(index int, local netip.Prefix) bool
	Close() error
}
