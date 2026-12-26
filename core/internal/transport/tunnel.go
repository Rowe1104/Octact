package transport

import (
	"context"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
	p "octact/core/internal/protocol"
	"octact/core/ports"
)

type controlKey struct{}

func Control(ctx context.Context) *Session   { s, _ := ctx.Value(controlKey{}).(*Session); return s }
func (s *Session) Lifetime() context.Context { return s.ctx }

type tunnelHandler func(*Session, []byte, ports.Stream) error

func (n *Node) InstallTunnel(h tunnelHandler) { n.tunnel = h }

// In the pinned Yamux release Close sends FIN but keeps Read usable.
// Only final teardown interrupts reads and returns the stream quota.
type wireStream struct {
	*yamux.Stream
	session *Session
	once    sync.Once
	accept  bool
}

func (w *wireStream) CloseWrite() error { return w.Stream.Close() }
func (w *wireStream) Close() error {
	var err error
	w.once.Do(func() { w.SetDeadline(time.Now()); err = w.Stream.Close(); <-w.session.streams })
	return err
}
func (w *wireStream) Write(b []byte) (int, error) {
	if w.accept {
		w.accept = false
		if !w.session.valid() || len(b) != 1 || !quiet(w.Stream) {
			return 0, p.ErrStream
		}
		n, err := w.Stream.Write(b)
		if err == nil && b[0] == 1 {
			err = w.SetDeadline(time.Time{})
		}
		return n, err
	}
	return w.Stream.Write(b)
}

func (s *Session) Attach(ctx context.Context, raw []byte) (ports.Stream, error) {
	a, err := p.Decode(p.Attach, raw)
	if err != nil || a["kind"] != "tunnel" || s.in || !s.valid() || ctx.Err() != nil {
		return nil, p.ErrStream
	}
	select {
	case s.streams <- struct{}{}:
	default:
		return nil, p.ErrLimit
	}
	st, err := s.mux.OpenStream()
	if err != nil {
		<-s.streams
		return nil, p.ErrStream
	}
	w := &wireStream{Stream: st, session: s}
	until := time.Now().Add(attachWait)
	if d, ok := ctx.Deadline(); ok && d.Before(until) {
		until = d
	}
	st.SetDeadline(until)
	stop := context.AfterFunc(ctx, func() { w.Close() })
	if st.StreamID() > 1 && st.StreamID()%2 == 1 && p.WriteAttach(st, raw) == nil {
		yes, e := p.ReadAcceptance(st)
		if e == nil && yes && stop() && ctx.Err() == nil && s.valid() && st.SetDeadline(time.Time{}) == nil {
			return w, nil
		}
	}
	stop()
	w.Close()
	return nil, p.ErrStream
}
