package ipc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"io"
	"strings"
	"time"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

// Event carries one received message or data block. Capture is only released
// with a fully validated success. Sync chunks must be staged until End.
type Event struct {
	Message       Object
	Data          []byte
	End, Terminal bool
	Capture       []byte
}

// Channel is bound to one call. ctx signals cancel, terminal or link loss.
// Request and received events are transferred to the application.
type Channel struct {
	m               *Mux
	num             uint32
	id, verb        string
	ctx             context.Context
	cancel          context.CancelFunc
	Request         Object
	queue           chan Event
	bound           *protocol.Call
	follow          bool
	declared        BlobMessage
	transfer        *transfer
	reveal          *pending
	shown, canceled bool
	noticeID        uint64
	waiting         bool
}

type BlobMessage struct {
	Bytes  uint64
	SHA256 string
}
type transfer struct {
	stream  bool
	ended   [2]bool
	digest  hash.Hash
	size    uint64
	meta    BlobMessage
	capture []byte
	stall   *time.Timer
}

func (ch *Channel) Context() context.Context { return ch.ctx }
func (ch *Channel) Receive(ctx context.Context) (Event, error) {
	// A buffered terminal event wins over cancellation at the same instant.
	select {
	case e := <-ch.queue:
		return e, nil
	default:
	}
	select {
	case <-ch.ctx.Done():
		select {
		case e := <-ch.queue:
			return e, nil
		default:
			return Event{}, ch.ctx.Err()
		}
	case e := <-ch.queue:
		return e, nil
	case <-ctx.Done():
		return Event{}, ctx.Err()
	case <-ch.m.ctx.Done():
		return Event{}, io.ErrClosedPipe
	}
}

func (m *Mux) begin(n uint32, o Object) (*Channel, error) {
	if m.ctx.Err() != nil {
		return nil, io.ErrClosedPipe
	}
	if m.next == 0 || n != m.next || len(m.calls) >= MaxInFlight || m.cfg.Endpoint == ports.EndpointStop {
		return nil, protocol.ErrStream
	}
	ch := &Channel{m: m, num: n, Request: o, queue: make(chan Event, StreamQueueChunks), id: str(o, "id"), verb: str(o, "op")}
	c := m.cfg
	if m.watch != (ch.verb == "watch") {
		return nil, ErrAuth
	}
	switch ch.verb {
	case "watch":
		if n != 1 {
			return nil, ErrAuth
		}
	case "hosts":
		if c.Endpoint != ports.EndpointAPI {
			return nil, ErrAuth
		}
	case "admin":
		if c.Endpoint != ports.EndpointAdmin {
			return nil, ErrAuth
		}
		ch.id = str(o, "request_id")
		ch.verb = str(o, "verb")
		if ch.verb == "policy" {
			ch.verb = str(o["args"].(Object), "action")
		}
		if ch.verb == "invite" {
			if c.Invitations == nil || c.initiator() && c.Display == nil || !c.Invitations.claim(ch.id, m.abort) {
				return nil, ErrAuth
			}
		}
	case "call":
		rpc := o["rpc"].(Object)
		ch.id = str(rpc, "id")
		ch.verb = str(rpc, "method")
		if c.Link == LinkA {
			if c.Endpoint != ports.EndpointAPI || number(o, "generation") != 0 {
				return nil, ErrAuth
			}
		} else if !strings.HasPrefix(ch.verb, "gui.") || number(o, "generation") != c.Generation || !c.Session.Ready(c.Generation) {
			return nil, ErrAuth
		}
		b, err := protocol.Encode(protocol.Request, rpc)
		if err != nil {
			return nil, err
		}
		bound, err := protocol.Bind(b)
		if err != nil {
			return nil, err
		}
		ch.bound = &bound
		payload := rpc["params"].(Object)["payload"].(Object)
		ch.follow = ch.verb == "log.tail" && str(payload, "stream") != ""
		ch.declared = metadata(payload)
	default:
		return nil, protocol.ErrRequest
	}
	if m.ids[ch.id] {
		return nil, protocol.ErrStream
	}
	ch.ctx, ch.cancel = context.WithCancel(m.ctx)
	m.ids[ch.id] = true
	m.next++
	m.calls[n] = ch
	return ch, nil
}

func (m *Mux) Call(o Object) (*Channel, error) {
	if !m.cfg.initiator() {
		return nil, ErrAuth
	}
	raw, err := EncodeJSONObject(o)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	msg, err := parseMessage(raw)
	if err != nil {
		return nil, err
	}
	m.write.Lock()
	defer m.write.Unlock()
	m.mu.Lock()
	ch, err := m.begin(m.next, msg)
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if err = m.transmit(Frame{KindJSON, ch.num, raw}); err != nil {
		return nil, err
	}
	return ch, nil
}

func (ch *Channel) Send(o Object) error {
	raw, err := EncodeJSONObject(o)
	if err != nil {
		return err
	}
	defer clear(raw)
	msg, err := parseMessage(raw)
	if err != nil {
		return err
	}
	if msg["op"] == "reveal" || msg["op"] == "shown" {
		return ErrAuth
	}
	return ch.send(Frame{KindJSON, ch.num, raw}, msg)
}
func (ch *Channel) Chunk(data []byte) error { return ch.send(Frame{KindBinary, ch.num, data}, nil) }
func (ch *Channel) End() error              { return ch.send(Frame{KindEnd, ch.num, nil}, nil) }
func (ch *Channel) send(f Frame, o Object) error {
	m := ch.m
	m.write.Lock()
	defer m.write.Unlock()
	m.mu.Lock()
	if m.calls[ch.num] != ch {
		m.mu.Unlock()
		return io.ErrClosedPipe
	}
	_, err := ch.advance(f, o, m.cfg.initiator())
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return m.transmit(f)
}

func (m *Mux) readLoop() {
	defer m.abort()
	for {
		f, err := ReadFrame(m.conn)
		if err != nil {
			return
		}
		m.idle.Reset(DefaultIdleTimeout)
		if m.receive(f) != nil {
			return
		}
	}
}
func (m *Mux) receive(f Frame) error {
	var o Object
	if f.Kind == KindJSON {
		defer clear(f.Body)
		var err error
		o, err = protocol.ParseObject(f.Body)
		if err != nil {
			return err
		}
	}
	if f.Channel == 0 {
		return m.onControl(o)
	}
	m.mu.Lock()
	ch := m.calls[f.Channel]
	if ch == nil {
		if m.cfg.initiator() || f.Kind != KindJSON {
			m.mu.Unlock()
			return protocol.ErrStream
		}
		var err error
		ch, err = m.begin(f.Channel, o)
		m.mu.Unlock()
		if err != nil {
			return err
		}
		if m.watch {
			return m.cfg.Indicator.subscribe(ch)
		}
		select {
		case m.incoming <- ch:
			return nil
		case <-m.ctx.Done():
			return io.ErrClosedPipe
		}
	}
	event, err := ch.advance(f, o, !m.cfg.initiator())
	m.mu.Unlock()
	if err != nil {
		return err
	}
	switch o["op"] {
	case "visible":
		if !m.cfg.Indicator.visible(number(o, "generation")) {
			return ErrAuth
		}
		return nil
	case "reveal":
		return ch.display(str(o, "uri"))
	case "shown", "cancel":
		return nil
	}
	if event == nil {
		return nil
	}
	if event.Terminal {
		defer ch.cancel()
	}
	timer := time.NewTimer(DefaultStreamStallTimeout)
	defer timer.Stop()
	select {
	case ch.queue <- *event:
		return nil
	case <-m.ctx.Done():
		return io.ErrClosedPipe
	case <-timer.C:
		return ErrTimeout
	}
}

func (ch *Channel) dispose() {
	ch.cancel()
	ch.release()
}
func (ch *Channel) release() {
	if ch.verb == "invite" {
		ch.m.cfg.Invitations.burn(ch.id)
	}
	if t := ch.transfer; t != nil {
		if t.stall != nil {
			t.stall.Stop()
		}
		clear(t.capture)
		t.capture = nil
	}
	if ch.reveal != nil {
		ch.reveal.finish(false)
	}
}

// advance is the single ordering check for both directions. No blocking I/O
// or user callbacks are permitted while holding m.mu.
func (ch *Channel) advance(f Frame, o Object, fromCaller bool) (*Event, error) {
	if f.Kind != KindJSON {
		return ch.data(f, fromCaller)
	}
	e := &Event{Message: o}
	switch o["op"] {
	case "cancel":
		if !fromCaller || ch.canceled || ch.verb == "watch" {
			return nil, protocol.ErrStream
		}
		ch.canceled = true
		// A caller sending cancel still owns the reply and must wait for a
		// terminal result or link loss. Only signal work cancellation at the peer.
		if !ch.m.cfg.initiator() {
			ch.cancel()
		}
		if ch.reveal != nil {
			ch.reveal.finish(false)
		}
		return nil, nil
	case "notice":
		if fromCaller || ch.verb != "watch" {
			return nil, ErrAuth
		}
		n := number(o, "generation")
		if n < ch.noticeID || o["state"] == "controlled" && (ch.waiting || n == ch.noticeID) {
			return nil, protocol.ErrStream
		}
		ch.noticeID = n
		ch.waiting = o["state"] == "controlled"
	case "visible":
		if !fromCaller || ch.verb != "watch" || !ch.waiting || ch.noticeID != number(o, "generation") {
			return nil, ErrAuth
		}
		ch.waiting = false
	case "shown", "reveal":
		return nil, ch.private(o, fromCaller)
	case "stream", "blob":
		if err := ch.startTransfer(o, fromCaller); err != nil {
			return nil, err
		}
	case nil:
		if fromCaller || ch.id != o["id"] || ch.verb == "watch" {
			return nil, protocol.ErrStream
		}
		if ch.bound != nil {
			if _, err := ch.bound.DecodeResponse(f.Body); err != nil {
				return nil, err
			}
		} else if r, ok := o["result"].(Object); ok && !validResult(ch.verb, r) {
			return nil, protocol.ErrRequest
		}
		if result, ok := o["result"].(Object); ok {
			if ch.verb == "invite" && !ch.shown {
				return nil, ErrAuth
			}
			t := ch.transfer
			if t == nil && (ch.verb == "gui.capture" || ch.verb == "sync.apply" || ch.follow) || t != nil && (!t.ended[0] || !t.ended[1]) {
				return nil, protocol.ErrStream
			}
			if ch.verb == "gui.capture" {
				if metadata(result) != t.meta {
					return nil, protocol.ErrStream
				}
				e.Capture = t.capture
				t.capture = nil
			}
		}
		e.Terminal = true
		delete(ch.m.calls, ch.num)
		if ch.m.cfg.initiator() {
			ch.release()
		} else {
			ch.dispose()
		}
	default:
		return nil, protocol.ErrStream
	}
	return e, nil
}

func metadata(o Object) BlobMessage { return BlobMessage{number(o, "bytes"), str(o, "sha256")} }
func (ch *Channel) startTransfer(o Object, caller bool) error {
	if ch.transfer != nil || ch.canceled {
		return protocol.ErrStream
	}
	t := &transfer{stream: o["op"] == "stream", meta: metadata(o)}
	switch ch.verb {
	case "gui.capture":
		if caller || t.stream || t.meta.Bytes == 0 || t.meta.Bytes > MaxCaptureBlob {
			return protocol.ErrStream
		}
		t.ended[1] = true
	case "sync.apply":
		if !caller || t.stream || t.meta != ch.declared {
			return protocol.ErrStream
		}
		t.ended[0] = true
	case "log.tail":
		if caller || !ch.follow || !t.stream {
			return protocol.ErrStream
		}
	case "tunnel.open":
		if caller || !t.stream {
			return protocol.ErrStream
		}
	default:
		return protocol.ErrStream
	}
	if !t.stream {
		t.digest = sha256.New()
	}
	t.stall = time.AfterFunc(DefaultStreamStallTimeout, ch.m.abort)
	ch.transfer = t
	return nil
}
func (ch *Channel) data(f Frame, caller bool) (*Event, error) {
	t := ch.transfer
	dir := 0
	if caller {
		dir = 1
	}
	if len(f.Body) > MaxBinary || t == nil || ch.canceled || t.ended[dir] || checkFrameHeader(f.Kind, uint32(len(f.Body))) != nil {
		return nil, protocol.ErrStream
	}
	if f.Kind == KindEnd {
		if !t.stream && (t.size != t.meta.Bytes || hex.EncodeToString(t.digest.Sum(nil)) != t.meta.SHA256) {
			return nil, protocol.ErrStream
		}
		t.ended[dir] = true
		if t.ended[0] && t.ended[1] {
			t.stall.Stop()
		} else {
			t.stall.Reset(DefaultStreamStallTimeout)
		}
		return &Event{End: true}, nil
	}
	if ch.verb == "log.tail" {
		if caller || t.size+uint64(len(f.Body)) > 16<<20 {
			return nil, protocol.ErrStream
		}
		if _, err := protocol.DecodeLogLine(f.Body); err != nil {
			return nil, err
		}
	}
	if !t.stream {
		if t.size+uint64(len(f.Body)) > t.meta.Bytes {
			return nil, protocol.ErrStream
		}
		t.digest.Write(f.Body)
	}
	t.size += uint64(len(f.Body))
	t.stall.Reset(DefaultStreamStallTimeout)
	if ch.verb == "gui.capture" {
		if ch.m.cfg.initiator() {
			t.capture = append(t.capture, f.Body...)
		}
		return nil, nil
	}
	return &Event{Data: f.Body}, nil
}
