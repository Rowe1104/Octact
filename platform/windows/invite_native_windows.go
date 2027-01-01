//go:build octact_native

package main

import (
	"errors"
	"net/netip"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"

	"octact/core/ports"
)

var _ ports.InviteLinkMonitor = platform{}

// One callback thunk for the lifetime of the process. A notification
// invalidates all watches, without retaining a Go pointer in Windows.
var inviteGeneration atomic.Uint64
var inviteChanged = windows.NewCallback(func(_, _, _ uintptr) uintptr {
	inviteGeneration.Add(1)
	return 0
})

type inviteWatch struct {
	handles []windows.Handle
	closed  atomic.Bool
	once    sync.Once
	err     error
}

func (platform) WatchInviteLink() (ports.InviteLinkWatch, error) {
	w := new(inviteWatch)
	for _, register := range []func(uint16, uintptr, unsafe.Pointer, bool, *windows.Handle) error{
		windows.NotifyIpInterfaceChange, windows.NotifyUnicastIpAddressChange,
	} {
		var h windows.Handle
		if err := register(windows.AF_UNSPEC, inviteChanged, nil, false, &h); err != nil {
			return nil, errors.Join(err, w.Close())
		}
		w.handles = append(w.handles, h)
	}
	return w, nil
}

func (*inviteWatch) Generation() uint64 { return inviteGeneration.Load() }

func (w *inviteWatch) Active(index int, local netip.Prefix) bool {
	if w.closed.Load() || index <= 0 || !local.IsValid() {
		return false
	}
	link := windows.MibIfRow2{InterfaceIndex: uint32(index)}
	if windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &link) != nil ||
		link.OperStatus != windows.IfOperStatusUp || link.AdminStatus != 1 ||
		link.Type == windows.IF_TYPE_SOFTWARE_LOOPBACK || link.InterfaceLuid == 0 {
		return false
	}
	addr := windows.MibUnicastIpAddressRow{InterfaceLuid: link.InterfaceLuid, Address: socketAddress(local.Addr())}
	return windows.GetUnicastIpAddressEntry(&addr) == nil &&
		addr.DadState == windows.IpDadStatePreferred && addr.SkipAsSource == 0 &&
		int(addr.OnLinkPrefixLength) == local.Bits() && !w.closed.Load()
}

func (w *inviteWatch) Close() error {
	w.once.Do(func() {
		w.closed.Store(true)
		for _, h := range w.handles {
			w.err = errors.Join(w.err, windows.CancelMibChangeNotify2(h))
		}
	})
	return w.err
}
