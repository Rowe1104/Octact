package ports

import (
	"context"
	"io"
	"net/netip"
	"sync"
)

type Stream interface {
	io.ReadWriteCloser
	CloseWrite() error
}

type Listener interface {
	Accept() (Stream, error)
	Close() error
}

// Listen binds only exclusive IPv4 loopback. Dial uses literal IPs and
// verifies the connected peer. The caller must deny shared-host listeners
// unless a local administrator has explicitly approved them.
type TCP interface {
	Listen(context.Context, uint16) (Listener, error)
	Dial(context.Context, netip.AddrPort) (Stream, error)
}

// TunnelPeer belongs to one authenticated outbound session. Open returns
// a validated remote ID. Attach opens a new client stream, writes the
// supplied header and returns only after 01. Close releases the remote
// lease using a separately reserved request_id, without automatic retry.
type TunnelPeer interface {
	Open(context.Context, []byte) (string, error)
	Attach(context.Context, []byte) (Stream, error)
	Close(context.Context, string) error
}

// Forward relays one TCP stream until both halves finish. The caller owns
// cancellation and closes both endpoints to interrupt blocked I/O. Recheck
// the lease before each read and before forwarding every block.
func Forward(a, b Stream, check func(bool) error) {
	var pumps sync.WaitGroup
	copyHalf := func(dst, src Stream) {
		buf := make([]byte, 32768)
		for check(false) == nil {
			n, err := src.Read(buf)
			if n > 0 {
				if check(true) != nil {
					break
				}
				if m, e := dst.Write(buf[:n]); e != nil || m != n {
					break
				}
			}
			if err == io.EOF && dst.CloseWrite() == nil {
				return
			}
			if err != nil {
				break
			}
		}
		a.Close()
		b.Close()
	}
	pumps.Go(func() { copyHalf(a, b) })
	pumps.Go(func() { copyHalf(b, a) })
	pumps.Wait()
}
