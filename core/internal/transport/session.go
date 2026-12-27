package transport

import (
	"context"
	"errors"
	"io"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	p "octact/core/internal/protocol"
)

type handler func(context.Context, p.Object, *DataStream) (p.Object, error)
type invocation struct {
	cancel   context.CancelFunc
	response chan []byte
}

// The caller and writer compete once for ownership of a queued request.
// If the writer wins it must report whether the entire frame was sent.
type ticket struct {
	claimed atomic.Bool
	result  chan error
}
type write struct {
	raw  []byte
	sent *ticket
	ctx  context.Context
}

type Session struct {
	*link
	remoteOS     string
	methods      []string
	done         chan struct{}
	wg           sync.WaitGroup
	closing      bool
	writes       chan write
	mu           sync.Mutex
	calls        map[string]*invocation
	seen, tokens map[string]bool
	streams      chan struct{}
	waiting      map[string]*match
	paceMu       sync.Mutex
	next         time.Time
}

func (l *link) hello() (*Session, error) {
	start := time.Now()
	ok := false
	defer func() {
		if !ok {
			l.close()
		}
	}()
	raw, err := p.Encode(p.Hello, p.Object{"node_id": l.n.store.Fingerprint(), "protocol_version": p.Version,
		"os": runtime.GOOS, "arch": runtime.GOARCH, "methods": l.n.methods})
	if err != nil {
		return nil, err
	}
	if !l.in && l.writeControl(l.control, raw) != nil {
		return nil, auth
	}
	remote, err := p.ReadControl(l.control)
	if err != nil {
		return nil, auth
	}
	methods, err := p.Negotiate(remote, l.peer.FP, l.n.methods)
	if err != nil {
		return nil, err
	}
	if !l.valid() || l.in && l.writeControl(l.control, raw) != nil || l.control.SetDeadline(time.Time{}) != nil {
		return nil, auth
	}
	if tr := l.trace(); tr != nil {
		tr.hello.Store(elapsed(start))
	}
	hello, _ := p.Decode(p.Hello, remote)
	s := &Session{remoteOS: hello["os"].(string), link: l, methods: methods, done: make(chan struct{}), writes: make(chan write, 32),
		calls: map[string]*invocation{}, seen: map[string]bool{}, tokens: map[string]bool{}, streams: make(chan struct{}, 8), waiting: map[string]*match{}}
	s.wg.Go(func() { s.writer(s.control) })
	s.wg.Go(s.reader)
	if l.in {
		s.wg.Go(s.acceptData)
	} else {
		s.wg.Go(l.rejectExtra)
	}
	go func() {
		<-l.ctx.Done()
		s.mu.Lock()
		s.closing = true
		s.mu.Unlock()
		l.close()
		s.wg.Wait()
		close(s.done)
	}()
	ok = true
	return s, nil
}

func (s *Session) Close()                { s.cancel(); <-s.done }
func (s *Session) Done() <-chan struct{} { return s.done }
func (s *Session) Methods() []string     { return slices.Clone(s.methods) }

func (s *Session) writer(dst io.Writer) {
	defer s.cancel()
	for {
		select {
		case <-s.ctx.Done():
			return
		case w := <-s.writes:
			if w.sent != nil && !w.sent.claimed.CompareAndSwap(false, true) {
				continue
			}
			if w.ctx.Err() != nil {
				if w.sent != nil {
					w.sent.result <- s.contextError(w.ctx)
				}
				continue
			}
			if !s.valid() {
				return
			}
			if s.control.SetWriteDeadline(time.Now().Add(stall)) != nil || s.writeControl(dst, w.raw) != nil {
				// A short header or body corrupts framing. Never retry the request.
				if w.sent != nil {
					w.sent.result <- p.ErrStream
				}
				return
			}
			if w.sent != nil {
				w.sent.result <- nil
			}
		}
	}
}

func (s *Session) enqueue(w write) bool {
	select {
	case s.writes <- w:
		return true
	default:
		if w.sent == nil {
			s.cancel()
		}
		return false
	}
}
func (s *Session) reply(id any, err error) {
	b, e := p.Encode(p.Failure, failure(id, err))
	if e != nil {
		s.cancel()
		return
	}
	s.enqueue(write{raw: b, ctx: s.ctx})
}

func (s *Session) reader() {
	defer s.cancel()
	for {
		raw, err := p.ReadControl(s.control)
		start := time.Now()
		if err != nil || !s.valid() {
			return
		}
		id, _ := p.CorrelationID(raw).(string)
		if !s.in {
			c := s.lookup(id)
			if c == nil {
				return
			}
			select {
			case c.response <- raw:
			default:
				return
			}
			continue
		}
		if id == "" {
			if msg, err := p.Decode(p.Cancel, raw); err == nil {
				if c := s.lookup(msg["params"].(p.Object)["id"].(string)); c != nil {
					c.cancel()
				}
				continue
			}
		}
		req, err := p.Decode(p.Request, raw)
		if err != nil {
			s.reply(p.CorrelationID(raw), err)
			continue
		}
		call, err := p.Bind(raw)
		if err != nil {
			return
		}
		ctx, cancel := context.WithDeadline(s.ctx, start.Add(budget(req)))
		if err := s.register(req, &invocation{cancel: cancel}); err != nil {
			cancel()
			s.reply(id, err)
			continue
		}
		s.wg.Go(func() {
			defer cancel()
			defer s.remove(id)
			s.serve(ctx, req, call)
		})
	}
}

func (s *Session) lookup(id string) *invocation {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[id]
}

func (s *Session) remove(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.calls, id)
}
func token(req p.Object) string {
	v, _ := req["params"].(p.Object)["payload"].(p.Object)["stream"].(string)
	return v
}

func (s *Session) register(req p.Object, c *invocation) error {
	id := req["id"].(string)
	method := req["method"].(string)
	stream := token(req)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen[id] {
		return p.ErrRequest
	}
	if len(s.seen) >= 4096 {
		s.cancel()
		return p.ErrLimit
	}
	s.seen[id] = true
	if !slices.Contains(s.methods, method) {
		return p.ErrMethod
	}
	if len(s.calls) >= 16 {
		return busy
	}
	if stream != "" {
		if s.tokens[stream] {
			return p.ErrStream
		}
		s.tokens[stream] = true
	}
	s.calls[id] = c
	return nil
}

func (s *Session) serve(ctx context.Context, req p.Object, call p.Call) {
	id := req["id"].(string)
	var data *DataStream
	var err error
	var result p.Object
	if s.n.handle == nil {
		err = p.ErrMethod
	} else if !s.authorized(req) {
		err = revoked
	} else if token(req) != "" {
		data, err = s.await(ctx, req, call)
		if data != nil {
			defer data.close()
		}
	}
	if err == nil && !s.authorized(req) {
		err = revoked
	}
	if err == nil && ctx.Err() == nil {
		result, err = s.n.handle(context.WithValue(context.WithValue(ctx, controlKey{}, s), leaseKey{}, s.lease), req, data)
		if data != nil && (err == nil || kind(req) == "log") {
			// End the log direction on rotation as well. The control reply
			// carries the provider failure; a short stream would mask it.
			if finish := data.finish(); err == nil {
				err = finish
			}
		}
	}
	switch {
	case !s.valid():
		err = revoked
	case !s.authorized(req):
		err = p.Code("ERR_SCOPE_DENIED")
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		err = timeout
	case ctx.Err() != nil:
		err = canceled
	}
	if err != nil {
		s.reply(id, err)
		return
	}
	b, e := call.EncodeResponse(success(id, result))
	if e != nil {
		s.reply(id, p.ErrInternal)
		return
	}
	if data != nil && kind(req) == "capture" {
		obj, e := call.DecodeResponse(b)
		if e != nil || !data.matches(obj["result"].(p.Object)) {
			s.reply(id, p.Code("ERR_HASH_MISMATCH"))
			return
		}
	}
	s.enqueue(write{raw: b, ctx: s.ctx})
}

func (s *Session) authorized(req p.Object) bool {
	if !s.valid() {
		return false
	}
	if !s.in {
		return true
	}
	switch req["method"] {
	case "exec.run", "process.launch", "process.kill", "pty.open", "pty.read", "pty.write", "pty.resize", "pty.close":
		return slices.Contains(s.peer.Scopes, "exec")
	case "process.list", "log.tail", "node.status", "node.doctor", "node.request_status", "sync.manifest":
		return slices.Contains(s.peer.Scopes, "readonly")
	case "sync.apply":
		return slices.Contains(s.peer.Scopes, "sync")
	case "tunnel.open", "tunnel.close", "tunnel.list":
		return slices.Contains(s.peer.Scopes, "tunnel")
	case "gui.act":
		return slices.Contains(s.peer.Scopes, "gui.input")
	case "gui.windows", "gui.snapshot", "gui.ocr", "gui.wait", "gui.capture":
		return slices.Contains(s.peer.Scopes, "gui.inspect")
	default:
		return false
	}
}

func (s *Session) contextError(ctx context.Context) error {
	if s.ctx.Err() != nil {
		return p.ErrStream
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return timeout
	}
	return canceled
}

func (s *Session) sendRequest(ctx context.Context, raw []byte) error {
	if ctx.Err() != nil {
		return s.contextError(ctx)
	}
	t := &ticket{result: make(chan error, 1)}
	if !s.enqueue(write{raw, t, ctx}) {
		return busy
	}
	select {
	case err := <-t.result:
		return err
	case <-ctx.Done():
		if t.claimed.CompareAndSwap(false, true) {
			return s.contextError(ctx)
		}
	}
	// Writing already started. Its bounded outcome decides whether to cancel
	// by id or tear down a damaged transport. A session exit can strand a ticket.
	select {
	case err := <-t.result:
		return err
	case <-s.ctx.Done():
		select {
		case err := <-t.result:
			return err
		default:
			return p.ErrStream
		}
	}
}

func (s *Session) cancelSent(id string, c *invocation, call p.Call) p.Object {
	msg, err := p.Encode(p.Cancel, p.Object{"jsonrpc": "2.0", "method": "octact.cancel", "params": p.Object{"id": id}})
	if err != nil || !s.enqueue(write{raw: msg, ctx: s.ctx}) {
		return nil
	}
	select {
	case raw := <-c.response:
		response, err := call.DecodeResponse(raw)
		if err != nil {
			s.cancel()
			return nil
		}
		return response
	case <-s.ctx.Done():
	case <-time.After(stall):
		s.cancel()
	}
	return nil
}

// Call requires a negotiated capability, a live lease and a bound request.
func (s *Session) Call(ctx context.Context, request p.Object, transfer func(context.Context, *DataStream) error) (p.Object, error) {
	start := time.Now()
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return nil, revoked
	}
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	if s.in || !s.valid() {
		return nil, revoked
	}
	raw, err := p.Encode(p.Request, request)
	if err != nil {
		return nil, err
	}
	req, err := p.Decode(p.Request, raw)
	if err != nil {
		return nil, err
	}
	call, err := p.Bind(raw)
	if err != nil {
		return nil, err
	}
	id := req["id"].(string)
	if (token(req) != "") != (transfer != nil) {
		return nil, p.ErrStream
	}
	ctx, cancel := context.WithDeadline(ctx, start.Add(budget(req)))
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	c := &invocation{cancel: cancel, response: make(chan []byte, 1)}
	if err = s.register(req, c); err != nil {
		return nil, err
	}
	defer s.remove(id)
	if err := s.sendRequest(ctx, raw); err != nil {
		return nil, err
	}
	var dataDone chan error
	var receipt *DataStream
	if transfer != nil && ctx.Err() == nil {
		dataDone = make(chan error, 1)
		go func() { dataDone <- s.transfer(ctx, req, transfer, &receipt) }()
		defer func() {
			cancel()
			if dataDone != nil {
				<-dataDone
			}
		}()
	}
	var response p.Object
	for {
		var cause error
		select {
		case body := <-c.response:
			response, err = call.DecodeResponse(body)
			if err != nil {
				s.cancel()
				return nil, err
			}
		case cause = <-dataDone:
			dataDone = nil
		case <-ctx.Done():
		}
		// Preserve a completed local validation failure even if the peer sent
		// its terminal response concurrently. It must never become a success.
		if dataDone != nil {
			select {
			case cause = <-dataDone:
				dataDone = nil
			default:
			}
		}
		if cause == nil || errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
			switch {
			case s.ctx.Err() != nil:
				cause = p.ErrStream
			case ctx.Err() != nil:
				cause = s.contextError(ctx)
			case errors.Is(cause, context.Canceled):
				cause = canceled
			case errors.Is(cause, context.DeadlineExceeded):
				cause = timeout
			}
		}
		if cause != nil {
			if response == nil && s.ctx.Err() == nil {
				response = s.cancelSent(id, c, call)
			}
			// A refused attach can close before its control reply arrives.
			// Only a validated failure may supersede the short-stream error.
			// Never turn a failed local validation or cancellation into success.
			if errors.Is(cause, p.ErrStream) && response["error"] != nil && s.valid() && ctx.Err() == nil {
				if remote, ok := p.ErrorCode(response["error"].(p.Object)); ok && remote != canceled {
					return response, nil
				}
			}
			return nil, cause
		}
		if response != nil && (response["error"] != nil || dataDone == nil) {
			if !s.valid() {
				return nil, revoked
			}
			if response["error"] == nil && receipt != nil && kind(req) == "capture" && !receipt.matches(response["result"].(p.Object)) {
				return nil, p.Code("ERR_HASH_MISMATCH")
			}
			// A terminal frame can beat the timer callback even after the
			// caller's deadline. Enforce the effective budget at delivery.
			if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
				return nil, timeout
			}
			return response, nil
		}
	}
}
