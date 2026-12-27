package transport

import (
	"bytes"
	"io"
	"net"
	"sync/atomic"
	"time"

	p "octact/core/internal/protocol"
)

// A trace belongs to a single disposable network. No network identifiers,
// peer-supplied strings or timestamps are exposed by diagnostics.
type linkTrace struct {
	tls, frame, reply, eof, hello atomic.Int64
}
type overlayConn struct {
	net.Conn
	trace *linkTrace
}

func (l *link) trace() *linkTrace {
	if c, ok := l.tcp.(*overlayConn); ok {
		return c.trace
	}
	return nil
}

// Send the framing prefix and a small control body as one yamux DATA
// message on virtual TCP. Neither a partial write nor an error is retried.
func (l *link) writeControl(dst io.Writer, raw []byte) error {
	if _, ok := l.tcp.(*overlayConn); !ok || len(raw) > 16<<10 {
		return p.WriteControl(dst, raw)
	}
	var frame bytes.Buffer
	frame.Grow(4 + len(raw))
	if err := p.WriteControl(&frame, raw); err != nil {
		return err
	}
	_, err := frame.WriteTo(dst)
	return err
}
func elapsed(t time.Time) int64 { return time.Since(t).Milliseconds() }
