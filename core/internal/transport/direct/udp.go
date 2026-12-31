package direct

import (
	"context"
	"crypto/tls"
	"net"
	"net/netip"

	"github.com/quic-go/quic-go"

	"octact/core/internal/protocol"
)

type datagram interface {
	net.PacketConn
	SetReadBuffer(int) error
	SetWriteBuffer(int) error
}

// Expose only the PacketConn data path. A promoted WriteMsgUDP would
// bypass the destination check. The server can only reply on its loopback
// address, and the dialer can only send to its one declared peer.
type packets struct {
	datagram
	ip   netip.Addr
	peer netip.AddrPort
}

func (p packets) WriteTo(b []byte, dst net.Addr) (int, error) {
	u, ok := dst.(*net.UDPAddr)
	if !ok || u.AddrPort().Addr() != p.ip || p.peer.IsValid() && u.AddrPort() != p.peer {
		return 0, protocol.ErrParams
	}
	return p.datagram.WriteTo(b, dst)
}

func listenUDP(bind netip.AddrPort, peer netip.AddrPort) (packets, error) {
	ip := bind.Addr()
	conn, err := net.ListenUDP("udp"+family(ip), net.UDPAddrFromAddrPort(bind))
	return packets{conn, ip, peer}, err
}

func dialUDP(ctx context.Context, addr netip.AddrPort, conf *tls.Config) (*quic.Conn, func(), error) {
	socket, err := listenUDP(netip.AddrPortFrom(addr.Addr(), 0), addr)
	if err != nil {
		return nil, nil, err
	}
	conn, err := quic.Dial(ctx, socket, net.UDPAddrFromAddrPort(addr), conf, streamConfig())
	if err != nil {
		socket.Close()
		return nil, nil, err
	}
	return conn, func() {
		conn.CloseWithError(0, "done")
		socket.Close()
	}, nil
}
