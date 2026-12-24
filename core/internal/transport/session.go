package transport

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"sync"
	"time"

	p "octact/core/internal/protocol"
)

type handler func(context.Context, p.Object, *DataStream) (p.Object, error)
type invocation struct {
	cancel   context.CancelFunc
	response chan []byte
}
type write struct {
	raw  []byte
	sent chan struct{}
	ctx  context.Context
}

type Session struct {
	*link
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
	if !l.in && p.WriteControl(l.control, raw) != nil {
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
	if !l.valid() || l.in && p.WriteControl(l.control, raw) != nil || l.control.SetDeadline(time.Time{}) != nil {
		return nil, auth
	}
	s := &Session{link: l, methods: methods, done: make(chan struct{}), writes: make(chan write, 32),
		calls: map[string]*invocation{}, seen: map[string]bool{}, tokens: map[string]bool{}, streams: make(chan struct{}, 8), waiting: map[string]*match{}}
	s.wg.Go(s.writer)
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

func (s *Session) writer() {
	defer s.cancel()
	for {
		select {
		case <-s.ctx.Done():
			return
		case w := <-s.writes:
			if !s.valid() || w.ctx.Err() != nil || s.control.SetWriteDeadline(time.Now().Add(stall)) != nil || p.WriteControl(s.control, w.raw) != nil {
				return
			}
			if w.sent != nil {
				close(w.sent)
			}
		}
	}
}

func (s *Session) enqueue(w write) bool {
	select {
	case s.writes <- w:
		return true
	default:
		s.cancel()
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
		result, err = s.n.handle(ctx, req, data)
		if err == nil && data != nil {
			err = data.finish()
		}
	}
	switch {
	case !s.authorized(req):
		err = revoked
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
	case "log.tail", "node.status":
		return slices.Contains(s.peer.Scopes, "readonly")
	case "sync.apply":
		return slices.Contains(s.peer.Scopes, "sync")
	case "gui.capture":
		return slices.Contains(s.peer.Scopes, "gui.inspect")
	default:
		return false
	}
}

// Call has no enabled production method yet. A common capability, a live
// outbound lease and a valid bound request are all required.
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
	sent := make(chan struct{})
	if ctx.Err() != nil || !s.enqueue(write{raw, sent, ctx}) {
		return nil, canceled
	}
	select {
	case <-sent:
	case <-ctx.Done():
		s.cancel()
		return nil, canceled
	}
	var dataDone chan error
	var receipt *DataStream
	var dataErr error
	if transfer != nil {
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
		select {
		case body := <-c.response:
			response, err = call.DecodeResponse(body)
			if err != nil {
				s.cancel()
				return nil, err
			}
			if response["error"] != nil {
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					return nil, timeout
				}
				if ctx.Err() != nil {
					return nil, canceled
				}
				return response, nil
			}
		case dataErr = <-dataDone:
			dataDone = nil
			if dataErr != nil {
				cancel()
			}
		case <-ctx.Done():
			if response == nil {
				msg, e := p.Encode(p.Cancel, p.Object{"jsonrpc": "2.0", "method": "octact.cancel", "params": p.Object{"id": id}})
				if e != nil || !s.enqueue(write{raw: msg, ctx: s.ctx}) {
					return nil, canceled
				}
				select {
				case raw := <-c.response:
					if _, e := call.DecodeResponse(raw); e != nil {
						s.cancel()
					}
				case <-s.ctx.Done():
					return nil, revoked
				case <-time.After(stall):
					s.cancel()
				}
			}
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, timeout
			}
			if dataErr != nil {
				return nil, dataErr
			}
			return nil, canceled
		}
		if response != nil && dataDone == nil && ctx.Err() == nil && s.valid() {
			if receipt != nil && kind(req) == "capture" && !receipt.matches(response["result"].(p.Object)) {
				return nil, p.Code("ERR_HASH_MISMATCH")
			}
			return response, nil
		}
	}
}
