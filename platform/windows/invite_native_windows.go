//go:build octact_native

package main

import (
	"net/netip"
	"sync/atomic"

	"octact/core/ports"
)

var _ ports.InviteLinkMonitor = platform{}

type inviteWatch struct {
	generation atomic.Uint64
	closed     atomic.Bool
	stop       func() error
}

func (platform) WatchInviteLink() (ports.InviteLinkWatch, error) {
	w := new(inviteWatch)
	stop, err := watchSourceChanges(func() { w.generation.Add(1) })
	if err != nil {
		return nil, err
	}
	w.stop = stop
	return w, nil
}

func (w *inviteWatch) Generation() uint64 { return w.generation.Load() }

func (w *inviteWatch) Active(index int, local netip.Prefix) bool {
	return !w.closed.Load() && activeSource(index, local) && !w.closed.Load()
}

func (w *inviteWatch) Close() error {
	w.closed.Store(true)
	return w.stop()
}
