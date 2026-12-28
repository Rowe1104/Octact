// Overlay provides an isolated, two-address EasyTier data plane.
// All supported builds link the WASM core. Neither role installs a TUN,
// exports host ports or passes credentials through files or process arguments.
package transport

import (
	"context"
	"net"
	"octact/core/internal/protocol"
)

const OverlayAddress = "10.79.67.1:7680"
const OverlayUnreachable = protocol.Code("ERR_NODE_UNREACHABLE")

type Overlay interface {
	Listen() (net.Listener, error)
	Dial(context.Context) (net.Conn, error)
	DialPair(context.Context) (net.Conn, error)
	PeerVisible(context.Context) bool
	Diagnostics(context.Context) OverlayStats
	Close()
}

// OverlayStats contains only elapsed milliseconds, counters and a fixed route label.
type OverlayStats struct {
	Path                                                                             string
	PairDial, PairTries, PairTLS, PairFrame, PairReply, PairEOF                      int64
	BusinessDial, BusinessTries, BusinessTLS, Hello                                  int64
	STUNRequests, STUNResponses, STUNExpired, Controls, Direct, PunchWrites, Blocked int64
	Warm, DNS, Load, Start, Bootstrap, Ready                                         int64
	Resolved, STUNDNS, STUNAnswers, Candidates, NATKnown                             int64
}

type PrivateConnection = net.Conn
type PrivateSocket = net.Listener
