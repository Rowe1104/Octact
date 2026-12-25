package ipc

import (
	"context"
	"sync"
	"time"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

// Invitations belongs to the instance, across all authenticated admin links.
// Burn IDs for its lifetime. A duplicate also invalidates the pending display.
type Invitations struct {
	mu   sync.Mutex
	used map[string]func()
}

func (i *Invitations) claim(id string, abort func()) bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.used == nil {
		i.used = make(map[string]func())
	}
	if previous, ok := i.used[id]; ok {
		if previous != nil {
			previous()
		}
		return false
	}
	i.used[id] = abort
	return true
}
func (i *Invitations) burn(id string) {
	i.mu.Lock()
	i.used[id] = nil
	i.mu.Unlock()
}

type pending struct {
	secret   []byte
	deadline time.Time
	done     chan bool
}

func (p *pending) finish(ok bool) {
	if p.secret != nil {
		clear(p.secret)
		p.secret = nil
		p.done <- ok
	}
}

func (ch *Channel) private(o Object, caller bool) error {
	if ch.verb != "invite" || ch.m.cfg.Endpoint != ports.EndpointAdmin || ch.canceled || ch.shown || ch.id != str(o, "request_id") {
		return ErrAuth
	}
	if o["op"] == "reveal" {
		if caller || ch.reveal != nil {
			return ErrAuth
		}
		ch.reveal = &pending{[]byte(str(o, "uri")), time.Now().Add(DefaultRevealAckTimeout), make(chan bool, 1)}
	} else {
		p := ch.reveal
		if !caller || p == nil || p.secret == nil || !time.Now().Before(p.deadline) {
			return ErrAuth
		}
		ch.shown = true
		p.finish(true)
	}
	return nil
}

// Reveal consumes the caller's buffer. Only a nil return permits activation.
// An ambiguous outcome burns the request and closes this admin link.
func (ch *Channel) Reveal(ctx context.Context, uri []byte) error {
	defer clear(uri)
	m := ch.m
	if m.cfg.initiator() || ch.verb != "invite" || !validURI(string(uri)) {
		return ErrAuth
	}
	ctx, cancel := context.WithTimeout(ctx, DefaultRevealAckTimeout)
	defer cancel()
	stop := context.AfterFunc(ctx, m.abort)
	defer stop()
	o := Object{"op": "reveal", "request_id": ch.id, "uri": string(uri)}
	raw, err := EncodeJSONObject(o)
	if err != nil {
		return err
	}
	defer clear(raw)
	if err = ch.send(Frame{KindJSON, ch.num, raw}, o); err != nil {
		m.abort()
		return err
	}
	clear(raw)
	clear(uri)
	m.mu.Lock()
	p := ch.reveal
	m.mu.Unlock()
	select {
	case ok := <-p.done:
		if ok && ctx.Err() == nil && m.ctx.Err() == nil {
			return nil
		}
	case <-ctx.Done():
	case <-m.ctx.Done():
	}
	m.abort()
	m.mu.Lock()
	p.finish(false)
	m.mu.Unlock()
	return ErrTimeout
}

// The native display callback borrows the buffer and must honor cancellation.
// Never publish the reveal as an ordinary Event or a JSON-RPC response.
func (ch *Channel) display(uri string) error {
	m := ch.m
	if !m.cfg.initiator() || m.cfg.Display == nil {
		return ErrAuth
	}
	secret := []byte(uri)
	defer clear(secret)
	ctx, cancel := context.WithDeadline(ch.ctx, ch.reveal.deadline)
	defer cancel()
	stop := context.AfterFunc(ctx, m.abort)
	defer stop()
	if m.cfg.Display(ctx, secret) != nil || ctx.Err() != nil {
		return ErrAuth
	}
	clear(secret)
	o := Object{"op": "shown", "request_id": ch.id}
	b, err := EncodeJSONObject(o)
	if err != nil {
		return protocol.ErrEncoding
	}
	return ch.send(Frame{KindJSON, ch.num, b}, o)
}
