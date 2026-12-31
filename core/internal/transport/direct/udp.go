package direct

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/netip"
	"sync"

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

type udpListener func(bind, peer netip.AddrPort) (packets, error)

// quic-go converts a failed Initial write to a local INTERNAL_ERROR without
// preserving its cause. Ignore later writes, including CONNECTION_CLOSE.
type dialPackets struct {
	packets
	first    sync.Once
	writeErr error
}

func (p *dialPackets) WriteTo(b []byte, dst net.Addr) (int, error) {
	n, err := p.packets.WriteTo(b, dst)
	p.first.Do(func() { p.writeErr = err })
	return n, err
}

func (listen udpListener) dial(ctx context.Context, addr netip.AddrPort, conf *tls.Config) (*quic.Conn, func(), error) {
	socket, err := listen(netip.AddrPortFrom(addr.Addr(), 0), addr)
	if err != nil {
		return nil, nil, err
	}
	p := &dialPackets{packets: socket}
	conn, err := quic.Dial(ctx, p, net.UDPAddrFromAddrPort(addr), conf, streamConfig())
	if err != nil {
		socket.Close()
		if errors.Is(err, &quic.TransportError{ErrorCode: quic.InternalError}) && p.writeErr != nil {
			err = p.writeErr
		}
		return nil, nil, err
	}
	return conn, func() {
		conn.CloseWithError(0, "done")
		socket.Close()
	}, nil
}
