//go:build octact_native && octact_ice_lab

package transport

import (
	"net"
	"net/netip"
	"testing"

	"octact/core/ports"
)

// No sockets: every call must take a fresh, complete snapshot. Reject
// inactive local addresses, aliases (even down ones), and subnet edges.
func TestFieldSnapshot(t *testing.T) {
	for _, tc := range []struct{ local, peer, alias, conflict string }{
		{"10.4.1.2/24", "10.4.2.255", "10.4.2.255/32", "10.4.2.1/24"},
		{"fd22::2/64", "fd31::1", "fd31::1/64", "fd22::2/80"},
	} {
		base := ports.FieldLink{Prefix: netip.MustParsePrefix(tc.local), Active: true, Index: 1}
		from := netip.AddrPortFrom(base.Prefix.Addr(), 41001)
		to := netip.AddrPortFrom(netip.MustParseAddr(tc.peer), 41002)
		entries := []ports.FieldLink{base}
		calls := 0
		var fail error
		open := func() *InviteUDP {
			entries = []ports.FieldLink{base}
			calls = 0
			p, err := NewFieldUDP(from.String(), from.String(), to.String(), func() ([]ports.FieldLink, error) { calls++; return entries, fail })
			if err != nil || !p.Available() || calls != 1 {
				t.Fatal("initial decision")
			}
			return p
		}
		for _, invalid := range [][]ports.FieldLink{
			nil, {{Prefix: base.Prefix, Index: 2, Active: true}}, {base, base}, {{Prefix: base.Prefix}}, {{Prefix: base.Prefix, Active: true, Loopback: true}},
			{base, {}}, {base, {Prefix: netip.MustParsePrefix(tc.alias)}}, {base, {Prefix: netip.MustParsePrefix(tc.conflict), Active: true, Index: 1}},
		} {
			p := open()
			entries = invalid
			before := calls
			if p.Available() || calls != before+1 {
				t.Fatal("incomplete or stale snapshot accepted")
			}
			entries = []ports.FieldLink{base}
			if p.Available() {
				t.Fatal("retired path revived")
			}
		}
		p := open()
		fail = net.ErrClosed
		if p.Available() {
			t.Fatal("unavailable platform snapshot fell back")
		}
	}
}
