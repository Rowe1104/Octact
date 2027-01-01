package transport

import (
	"context"
	"net"
	"net/netip"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

const (
	LANDialTimeout     = 1500 * time.Millisecond
	StatusProbeTimeout = 5 * time.Second
)

// Path identifies a pool, not a claim about the network scope. Keep these
// values stable for existing diagnostics and the two-way LAN/mesh ranking.
type Path int

const (
	LAN Path = iota
	MeshPath
	QUIC
	PathCount
)

func (p Path) String() string {
	switch p {
	case LAN:
		return "lan"
	case MeshPath:
		return "easytier"
	case QUIC:
		return "quic"
	default:
		return "unknown"
	}
}

type Policy uint8

const (
	NativeTCP Policy = iota
	Legacy
)

func (p Policy) Allows(path Path) bool {
	switch p {
	case NativeTCP:
		return path == LAN
	case Legacy:
		return path >= LAN && path < PathCount
	default:
		return false
	}
}

// PeerDialer exposes only the transports installed by the selected stack.
type PeerDialer struct {
	nativeOnly  bool
	PrepareMesh func(context.Context, config.Host) (bool, error)
	LANTimeout  time.Duration
	LANDial     func(ctx context.Context, addr string) (net.Conn, error)
	MeshDial    func(ctx context.Context, h config.Host) (net.Conn, error)
	MeshEnabled func() bool
}

func (d *PeerDialer) MeshAvailable() bool {
	return !d.nativeOnly && d.MeshDial != nil && (d.MeshEnabled == nil || d.MeshEnabled())
}

// DialPath opens exactly one raw TCP connection. Only the owner of the
// authenticated request can decide whether another path may be attempted.
func (d *PeerDialer) DialPath(ctx context.Context, path Path, h config.Host) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch path {
	case LAN:
		if d.LANDial != nil && h.LANAddr != "" {
			limit := d.LANTimeout
			if limit <= 0 {
				limit = LANDialTimeout
			}
			trial, cancel := context.WithTimeout(ctx, limit)
			defer cancel()
			return d.LANDial(trial, h.LANAddr)
		}
	case MeshPath:
		if !d.nativeOnly && d.MeshDial != nil {
			return d.MeshDial(ctx, h)
		}
	}
	return nil, protocol.ErrUnreachable
}

// NativePeerDialer accepts only an explicit numeric TCP entry. No proxy,
// name resolution, public discovery or UDP port inference is involved.
// A loopback entry is local-only and requires a local-only configuration.
func NativePeerDialer(listen string) *PeerDialer {
	local, _ := netip.ParseAddrPort(listen)
	return &PeerDialer{nativeOnly: true, LANDial: func(ctx context.Context, addr string) (net.Conn, error) {
		remote, err := netip.ParseAddrPort(addr)
		ip := remote.Addr()
		if err != nil || remote.Port() == 0 || ip.Zone() != "" || ip.Is4In6() ||
			!UsableIP(ip) && !(ip.IsLoopback() && local.Addr().IsLoopback()) {
			return nil, protocol.ErrUnreachable
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", remote.String())
	}}
}

// Exclude shared, documentation, benchmarking, transition and reserved
// addresses. A physical private/ULA link may still be on-link.
var globalIPv6 = netip.MustParsePrefix("2000::/3")
var specialNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

func UsableIP(ip netip.Addr) bool {
	if !ip.IsGlobalUnicast() || ip.Zone() != "" || ip.Is6() && !ip.IsPrivate() && !globalIPv6.Contains(ip) {
		return false
	}
	for _, prefix := range specialNetworks {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}
