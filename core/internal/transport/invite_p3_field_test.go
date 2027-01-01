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
			b, err := PinFieldBinding(from, func() ([]ports.FieldLink, error) { calls++; return entries, fail })
			if err != nil || calls != 1 {
				t.Fatal("bind snapshot")
			}
			p, err := b.Permit(from.String(), to.String())
			if err != nil || calls != 2 {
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

func TestFieldBindingHandoff(t *testing.T) {
	const service = "10.4.1.3:3001"
	const peer = "10.4.1.4:4001"
	bound := netip.MustParseAddrPort("10.4.1.2:2001")
	base := ports.FieldLink{Prefix: netip.MustParsePrefix("10.4.1.2/24"), Index: 3, Active: true}
	for _, phase := range []string{"no-observer", "before-observe", "after-observe", "after-allow", "after-cards"} {
		for _, change := range []string{"index", "prefix", "inactive"} {
			t.Run(phase+"/"+change, func(t *testing.T) {
				link := base
				b, err := PinFieldBinding(bound, func() ([]ports.FieldLink, error) { return []ports.FieldLink{link}, nil })
				if err != nil {
					t.Fatal(err)
				}
				mutate := func() {
					switch change {
					case "index":
						link.Index = 4
					case "prefix":
						link.Prefix = netip.MustParsePrefix("10.4.1.2/25")
					case "inactive":
						link.Active = false
					}
				}
				var obs *InviteUDP
				if phase != "no-observer" {
					if phase == "before-observe" {
						mutate()
					}
					obs, err = b.Permit(bound.String(), service)
					if phase == "before-observe" {
						if err == nil {
							t.Fatal("drift before observation")
						}
					} else if err != nil || !obs.Available() {
						t.Fatal("observation")
					}
				}
				if phase == "after-observe" || phase == "no-observer" {
					mutate()
				}
				p, err := b.Permit(bound.String(), peer)
				if phase == "after-allow" || phase == "after-cards" {
					if err != nil || phase == "after-cards" && !p.Available() {
						t.Fatal("peer")
					}
					mutate()
					if p.Available() {
						t.Fatal("inherited a changed interface")
					}
				} else if err == nil {
					t.Fatal("rebased on a different interface")
				}
				link = base
				if b.Available() || obs != nil && obs.Available() || p != nil && p.Available() {
					t.Fatal("restored retired binding")
				}
				if _, err = b.Permit(bound.String(), peer); err == nil {
					t.Fatal("replacement permission")
				}
			})
		}
	}
	entries := []ports.FieldLink{base}
	b, err := PinFieldBinding(bound, func() ([]ports.FieldLink, error) { return entries, nil })
	if err != nil {
		t.Fatal(err)
	}
	obs, err := b.Permit(bound.String(), service)
	if err != nil {
		t.Fatal(err)
	}
	p, err := b.Permit(bound.String(), peer)
	if err != nil {
		t.Fatal(err)
	}
	entries = append(entries, ports.FieldLink{Prefix: netip.MustParsePrefix("10.4.1.3/32")})
	if obs.Available() || !p.Available() || obs.Matches(net.UDPAddrFromAddrPort(bound), p.Peer()) || p.Matches(net.UDPAddrFromAddrPort(bound), obs.Peer()) {
		t.Fatal("destinations not isolated")
	}
	entries = entries[:1]
	if obs.Available() || !p.Available() {
		t.Fatal("restored denied service")
	}
}
