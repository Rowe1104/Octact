package transport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash"
	"io"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
	p "octact/core/internal/protocol"
)

const attachWait = 3 * time.Second

// Each rendezvous belongs to one authenticated session and inbound direction.
// The first arrival parks. Only the request worker may grant acceptance.
type match struct {
	raw    []byte
	stream *yamux.Stream
	ready  chan struct{}
}

func (s *Session) acceptData() {
	defer s.cancel()
	for {
		st, err := s.mux.AcceptStream()
		if err != nil {
			return
		}
		if st.StreamID() <= 1 || st.StreamID()%2 == 0 || !s.valid() {
			return
		}
		select {
		case s.streams <- struct{}{}:
			s.wg.Go(func() { s.attach(st) })
		default:
			// Do not let an uncooperative peer retain unlimited half-open streams.
			return
		}
	}
}

func (s *Session) discard(st *yamux.Stream) {
	st.SetWriteDeadline(time.Now().Add(attachWait))
	p.WriteAcceptance(st, false)
	st.Close()
	<-s.streams
}

func (s *Session) attach(st *yamux.Stream) {
	until := time.Now().Add(attachWait)
	st.SetDeadline(until)
	raw, err := p.ReadAttach(st)
	if err != nil {
		s.discard(st)
		return
	}
	obj, err := p.Decode(p.Attach, raw)
	if err != nil {
		s.discard(st)
		return
	}
	if obj["kind"] == "tunnel" {
		s.mu.Lock()
		token := obj["stream"].(string)
		fresh := !s.tokens[token] && len(s.tokens) < 65536
		if fresh {
			s.tokens[token] = true
		}
		s.mu.Unlock()
		if !fresh || s.n.tunnel == nil || !s.authorized(p.Object{"method": "tunnel.open"}) || !quiet(st) {
			s.discard(st)
			return
		}
		wire := &wireStream{Stream: st, session: s, accept: true}
		if s.n.tunnel(s, raw, wire) != nil {
			wire.Close()
		}
		return
	}
	id := obj["id"].(string)
	s.mu.Lock()
	if m := s.waiting[id]; m != nil && m.stream == nil {
		m.raw, m.stream = raw, st
		delete(s.waiting, id)
		close(m.ready)
		s.mu.Unlock()
		return
	}
	if s.waiting[id] != nil || len(s.waiting) >= 4 || s.seen[id] && s.calls[id] == nil {
		s.mu.Unlock()
		s.discard(st)
		return
	}
	m := &match{raw, st, make(chan struct{})}
	s.waiting[id] = m
	s.mu.Unlock()
	select {
	case <-m.ready:
		return
	case <-s.ctx.Done():
	case <-time.After(time.Until(until)):
	}
	s.mu.Lock()
	owned := s.waiting[id] == m
	if owned {
		delete(s.waiting, id)
	}
	s.mu.Unlock()
	if owned {
		s.discard(st)
	}
}

func (s *Session) await(ctx context.Context, req p.Object, call p.Call) (*DataStream, error) {
	id := req["id"].(string)
	s.mu.Lock()
	m := s.waiting[id]
	if m != nil {
		delete(s.waiting, id)
		close(m.ready)
		s.mu.Unlock()
	} else {
		if len(s.waiting) >= 4 {
			s.mu.Unlock()
			return nil, p.ErrStream
		}
		m = &match{ready: make(chan struct{})}
		s.waiting[id] = m
		s.mu.Unlock()
		select {
		case <-m.ready:
		case <-ctx.Done():
		case <-time.After(attachWait):
		}
		s.mu.Lock()
		if s.waiting[id] == m {
			delete(s.waiting, id)
			s.mu.Unlock()
			return nil, p.ErrStream
		}
		s.mu.Unlock()
	}
	if call.CheckAttach(m.raw, "") != nil || !quiet(m.stream) || ctx.Err() != nil || !s.authorized(req) || p.WriteAcceptance(m.stream, true) != nil {
		s.discard(m.stream)
		return nil, p.ErrStream
	}
	return s.wrap(ctx, req, m.stream), nil
}

// Reject pipelined payload already buffered before acceptance. The pinned
// Yamux Stream.Read drains buffered bytes even with an expired deadline.
func quiet(st *yamux.Stream) bool {
	if st.SetReadDeadline(time.Now()) != nil {
		return false
	}
	var b [1]byte
	n, err := st.Read(b[:])
	return n == 0 && err == yamux.ErrTimeout && st.SetReadDeadline(time.Time{}) == nil
}

func kind(req p.Object) string {
	switch req["method"] {
	case "sync.apply":
		return "sync"
	case "gui.capture":
		return "capture"
	case "log.tail":
		return "log"
	}
	return ""
}

func (s *Session) transfer(ctx context.Context, req p.Object, fn func(context.Context, *DataStream) error, receipt **DataStream) error {
	select {
	case s.streams <- struct{}{}:
	default:
		return p.ErrStream
	}
	st, err := s.mux.OpenStream()
	if err != nil {
		<-s.streams
		return p.ErrStream
	}
	d := s.wrap(ctx, req, st)
	defer d.close()
	st.SetDeadline(time.Now().Add(attachWait))
	raw, err := p.Encode(p.Attach, p.Object{"protocol_version": p.Version, "id": req["id"], "kind": kind(req), "stream": token(req)})
	if err != nil || !s.authorized(req) || p.WriteAttach(st, raw) != nil {
		return p.ErrStream
	}
	if yes, err := p.ReadAcceptance(st); err != nil || !yes {
		return p.ErrStream
	}
	if err := fn(ctx, d); err != nil {
		return err
	}
	*receipt = d
	return d.finish()
}

func (d *DataStream) matches(obj p.Object) bool {
	size, _ := obj["bytes"].(json.Number).Float64()
	return int(size) == d.count && obj["sha256"] == hex.EncodeToString(d.digest.Sum(nil))
}

// DataStream is valid only during its callback. Use one goroutine, honor
// cancellation, and stage received data until Call validates the terminal.
type DataStream struct {
	s          *Session
	st         *yamux.Stream
	req        p.Object
	ctx        context.Context
	cancel     context.CancelFunc
	send       bool
	digest     hash.Hash
	count      int
	ended      bool
	once       sync.Once
	queue      chan []byte
	writerDone chan struct{}
	writeErr   error
}

func (s *Session) wrap(ctx context.Context, req p.Object, st *yamux.Stream) *DataStream {
	ctx, cancel := context.WithCancel(ctx)
	d := &DataStream{s: s, st: st, req: req, ctx: ctx, cancel: cancel, send: s.in != (kind(req) == "sync"),
		digest: sha256.New(), queue: make(chan []byte, 4), writerDone: make(chan struct{})}
	context.AfterFunc(ctx, func() { st.SetDeadline(time.Now()) })
	return d
}

func (d *DataStream) close() {
	d.cancel()
	d.once.Do(func() { close(d.writerDone) })
	<-d.writerDone
	d.st.Close()
	<-d.s.streams
}

func (d *DataStream) check(b []byte) error {
	if len(b) == 0 || len(b) > p.MaxChunk {
		return p.ErrLimit
	}
	d.count += len(b)
	switch kind(d.req) {
	case "log":
		if d.count > 16<<20 {
			return p.ErrLimit
		}
		if _, err := p.DecodeLogLine(b); err != nil {
			return err
		}
	case "capture":
		if d.count > p.MaxJPEG {
			return p.ErrLimit
		}
	case "sync":
		if d.count > 512<<20 {
			return p.ErrLimit
		}
	default:
		return p.ErrStream
	}
	d.digest.Write(b)
	return nil
}

func (d *DataStream) Send(b []byte) error {
	if !d.send || d.ended || d.ctx.Err() != nil {
		return p.ErrStream
	}
	if err := d.check(b); err != nil {
		return err
	}
	d.start()
	select {
	case d.queue <- append([]byte(nil), b...):
		return nil
	case <-d.ctx.Done():
		return p.ErrStream
	case <-time.After(stall):
		d.cancel()
		return timeout
	}
}

func (d *DataStream) start() {
	d.once.Do(func() {
		go func() {
			err := d.write()
			if err != nil {
				d.cancel()
			}
			d.writeErr = err
			close(d.writerDone)
		}()
	})
}

// One outstanding pacing reservation per writer, in chunk order. Never hold
// the scheduler lock while a slow stream is waiting for window credit.
func (s *Session) pace(ctx context.Context, size int) error {
	s.paceMu.Lock()
	now := time.Now()
	if s.next.Before(now) {
		s.next = now
	}
	s.next = s.next.Add(time.Duration(size) * time.Second / (16 << 20))
	wait := s.next.Sub(now)
	s.paceMu.Unlock()
	select {
	case <-ctx.Done():
		return canceled
	case <-time.After(wait):
	}
	for len(s.writes) > 0 {
		select {
		case <-ctx.Done():
			return canceled
		case <-time.After(time.Millisecond):
		}
	}
	return nil
}

func (d *DataStream) write() error {
	for {
		select {
		case <-d.ctx.Done():
			return canceled
		case b, ok := <-d.queue:
			if d.s.pace(d.ctx, len(b)) != nil || !d.s.authorized(d.req) {
				return revoked
			}
			d.st.SetWriteDeadline(time.Now().Add(stall))
			if d.ctx.Err() != nil {
				return canceled
			}
			if !ok {
				return p.WriteChunk(d.st, p.End, nil)
			}
			if p.WriteChunk(d.st, p.Data, b) != nil {
				return p.ErrStream
			}
		}
	}
}

func (d *DataStream) Receive() ([]byte, error) {
	if d.send || d.ended || !d.s.authorized(d.req) {
		return nil, p.ErrStream
	}
	d.st.SetReadDeadline(time.Now().Add(stall))
	if d.ctx.Err() != nil {
		return nil, canceled
	}
	typ, b, err := p.ReadChunk(d.st)
	if err != nil || typ == p.Abort || !d.s.authorized(d.req) {
		return nil, p.ErrStream
	}
	if typ == p.End {
		d.ended = true
		return nil, io.EOF
	}
	if err := d.check(b); err != nil {
		return nil, err
	}
	if d.s.pace(d.ctx, len(b)) != nil || !d.s.authorized(d.req) {
		return nil, p.ErrStream
	}
	return b, nil
}

func (d *DataStream) finish() error {
	if !d.s.authorized(d.req) {
		return revoked
	}
	if kind(d.req) == "sync" {
		payload := d.req["params"].(p.Object)["payload"].(p.Object)
		if !d.matches(payload) {
			return p.Code("ERR_HASH_MISMATCH")
		}
	}
	if d.send {
		d.start()
		d.ended = true
		close(d.queue)
		<-d.writerDone
		return d.writeErr
	}
	if !d.ended {
		return p.ErrStream
	}
	return nil
}
