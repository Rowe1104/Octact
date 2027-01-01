//go:build octact_native && octact_ice_lab

package offlineice

import (
	"net/netip"
	"strings"

	"octact/core/internal/config"
)

// A routed experiment and a loopback rehearsal cannot share addresses.
func fieldAddress(raw string, loopback bool) (addr, error) {
	a, err := netip.ParseAddrPort(raw)
	ip := a.Addr()
	if err != nil || a.Port() == 0 || a.String() != raw || ip.Is4In6() || ip.Zone() != "" ||
		loopback && !fixtureIP(ip) || !loopback && !config.UsableIP(ip) {
		return addr{}, errDenied
	}
	return a, nil
}

type fieldOptions struct {
	issuer, loopback bool
	bind, service    addr
}

func parseField(args []string) (fieldOptions, error) {
	var f fieldOptions
	if len(args) != 3 && len(args) != 5 || args[0] != "issue" && args[0] != "read" ||
		args[1] != "loopback" && args[1] != "routed" {
		return f, errDenied
	}
	f.issuer, f.loopback = args[0] == "issue", args[1] == "loopback"
	var err error
	f.bind, err = fieldAddress(args[2], f.loopback)
	if err != nil {
		return f, err
	}
	if len(args) == 5 {
		f.service, err = fieldAddress(args[4], f.loopback)
		if args[3] != "--binding" || err != nil {
			return f, errDenied
		}
		if _, _, ok := config.InvitePair(args[2], args[4]); !ok {
			return f, errDenied
		}
	}
	return f, nil
}

// Only a local decision may supply the published and peer tuples. STUN
// provides an observation for comparison and cannot populate either field.
func (f fieldOptions) authorize(line string, observed addr) (addr, addr, error) {
	fields := strings.Split(line, " ")
	if len(fields) != 3 || fields[0] != "allow" {
		return addr{}, addr{}, errDenied
	}
	local, err := fieldAddress(fields[1], f.loopback)
	peer, other := fieldAddress(fields[2], f.loopback)
	_, _, publish := config.InvitePair(fields[1], fields[2])
	_, _, physical := config.InvitePair(f.bind.String(), fields[2])
	if err != nil || other != nil || !publish || !physical || local == f.service || peer == f.service ||
		f.service.IsValid() != observed.IsValid() || observed.IsValid() && observed != local {
		return addr{}, addr{}, errDenied
	}
	return local, peer, nil
}
