package transport

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"runtime"
	"time"

	p "octact/core/internal/protocol"
)

func uuid(now time.Time) string {
	var b [16]byte
	rand.Read(b[:])
	binary.BigEndian.PutUint64(b[:8], uint64(now.UnixMilli())<<16|uint64(b[6])<<8|uint64(b[7]))
	b[6] = b[6]&15 | 0x70
	b[8] = b[8]&63 | 128
	s := hex.EncodeToString(b[:])
	return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
}
func budget(req p.Object) time.Duration {
	ms, _ := req["params"].(p.Object)["timeout_ms"].(json.Number).Float64()
	return time.Duration(ms) * time.Millisecond
}
func failure(id any, err error) p.Object {
	var code p.Code
	if !errors.As(err, &code) {
		code = p.ErrInternal
	}
	num, ok := code.Number()
	if !ok {
		code = p.ErrInternal
		num, _ = code.Number()
	}
	return p.Object{"jsonrpc": "2.0", "id": id, "error": p.Object{"code": num, "message": string(code), "data": p.Object{"error_code": string(code), "retryable": false}}}
}
func success(id any, result p.Object) p.Object {
	return p.Object{"jsonrpc": "2.0", "id": id, "result": result}
}

func (l *link) rejectExtra() {
	if _, err := l.mux.AcceptStream(); err == nil {
		l.cancel()
	}
}

func (n *Node) Pair(ctx context.Context, alias, uri string) error {
	deadline, cancel := context.WithTimeout(ctx, 300*time.Second)
	defer cancel()
	ctx, endOp, e := n.begin(deadline)
	if e != nil {
		return e
	}
	defer endOp()
	end, _ := deadline.Deadline()
	r, tok, err := parseInvite(uri)
	if err != nil || !namePattern.MatchString(alias) || alias == "local" || r.FP == n.store.Fingerprint() {
		return auth
	}
	r.Name = alias
	r.Scopes = nil // URI scopes never grant authority.
	n.mu.Lock()
	_, exists := n.out.Peers[alias]
	allowed := ctx.Err() == nil && !exists && len(n.out.Peers) < 64 && n.allowed("pair", r)
	n.mu.Unlock()
	if !allowed {
		return auth
	}
	fp, err := n.gate.Confirm(ctx, alias)
	if err != nil || fp != r.FP || ctx.Err() != nil {
		return auth
	}
	l, err := n.dial(ctx, r, true)
	if err != nil {
		return err
	}
	defer l.close()
	go l.rejectExtra()
	if !l.valid() {
		return auth
	}
	req := p.Object{"jsonrpc": "2.0", "id": randomID(), "method": "pair.complete", "params": p.Object{
		"request_id": uuid(n.now()), "timeout_ms": time.Until(end).Milliseconds(),
		"payload": p.Object{"tok": tok, "client_name": n.name, "client_os": runtime.GOOS}}}
	raw, err := p.Encode(p.Request, req)
	if err != nil {
		return err
	}
	call, err := p.Bind(raw)
	if err != nil || p.WriteControl(l.control, raw) != nil || l.control.SetReadDeadline(end) != nil {
		return auth
	}
	raw, err = readPairReply(l.control, end)
	if err != nil {
		return auth
	}
	resp, err := call.DecodeResponse(raw)
	if err != nil {
		return err
	}
	if e, ok := resp["error"].(p.Object); ok {
		return p.Code(e["data"].(p.Object)["error_code"].(string))
	}
	result := resp["result"].(p.Object)
	if result["node_id"] != fp {
		return auth
	}
	for _, s := range result["scopes"].([]any) {
		r.Scopes = append(r.Scopes, s.(string))
	}
	n.commit.Lock()
	defer n.commit.Unlock()
	n.mu.Lock()
	defer n.mu.Unlock()
	if !l.validLocked() || !validScopes(r.Scopes) {
		return auth
	}
	return n.persist(false, alias, r, l.validLocked)
}

func readPairReply(control net.Conn, end time.Time) ([]byte, error) {
	raw, err := p.ReadControl(control)
	if err != nil {
		return nil, err
	}
	// Accept closes this one-shot link after WriteControl returns. Closing
	// first can race yamux's write completion even after we read the reply.
	// Require the end of this single response before committing any trust.
	if until := time.Now().Add(stall); until.Before(end) && control.SetReadDeadline(until) != nil {
		return nil, auth
	}
	var extra [1]byte
	if n, err := control.Read(extra[:]); n != 0 || err != io.EOF {
		return nil, auth
	}
	return raw, nil
}

func (l *link) complete() error {
	go l.rejectExtra()
	raw, err := p.ReadControl(l.control)
	if err != nil {
		return auth
	}
	received := l.n.now()
	req, err := p.Decode(p.Request, raw)
	if err != nil || req["method"] != "pair.complete" {
		return auth
	}
	call, err := p.Bind(raw)
	if err != nil {
		return err
	}
	// Any further byte, FIN or control error ends local approval.
	if l.control.SetReadDeadline(time.Time{}) != nil {
		return auth
	}
	go func() { var b [1]byte; l.control.Read(b[:]); l.cancel() }()
	a, err := l.n.consume(l.ctx, l.peer.FP, req["params"].(p.Object)["payload"].(p.Object), received.Add(budget(req)))
	if err == nil {
		timer := time.NewTimer(a.Expires.Sub(l.n.now()))
		defer timer.Stop()
		select {
		case err = <-a.result:
		case <-timer.C:
			err = timeout
		case <-l.ctx.Done():
			err = auth
		}
		l.n.mu.Lock()
		l.n.finish(a, err)
		l.n.mu.Unlock()
	}
	var resp p.Object
	if err != nil {
		resp = failure(req["id"], err)
	} else {
		resp = success(req["id"], p.Object{"node_id": l.n.store.Fingerprint(), "scopes": a.Scopes})
	}
	body, e := call.EncodeResponse(resp)
	if e != nil || l.control.SetWriteDeadline(time.Now().Add(stall)) != nil || p.WriteControl(l.control, body) != nil {
		return p.ErrStream
	}
	return err
}
