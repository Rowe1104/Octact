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

	"octact/core/internal/identity"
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
	return n.pair(ctx, alias, uri, false, nil)
}

// PairGuest returns a verified, read-only candidate. Only the caller can
// publish it under a fresh activation after fencing the previous session.
func (n *Node) PairGuest(ctx context.Context, alias, uri string, overlay bool) (identity.Peer, error) {
	var guest identity.Peer
	err := n.pair(ctx, alias, uri, overlay, &guest)
	return guest, err
}
func (n *Node) pair(ctx context.Context, alias, uri string, overlay bool, guest *identity.Peer) error {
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
	r.Overlay = overlay
	r.LAN = guest != nil && !overlay
	r.Scopes = nil // URI scopes never grant authority.
	n.mu.Lock()
	_, exists := n.out.Peers[alias]
	if n.tempOut != nil && (guest == nil && (n.tempOut.Name == alias || n.tempOut.FP == r.FP) || guest != nil && (n.tempOut.FP != r.FP || n.tempOut.Name != alias)) {
		exists = true
	}
	allowed := ctx.Err() == nil && !exists && len(n.out.Peers) < 64 && n.allowed("pair", r)
	n.mu.Unlock()
	if !allowed {
		return auth
	}
	progress := pairProgress(ctx)
	progress.stage("review")
	fp, err := n.gate.Confirm(ctx, alias)
	if err != nil && overlay {
		switch err {
		case OverlayUnreachable, p.Code("ERR_UNAVAILABLE"), p.Code("ERR_HASH_MISMATCH"):
			return err
		}
	}
	if progress != nil && ctx.Err() != nil && fp == "" && err != nil {
		return pairIO(ctx, ctx.Err())
	}
	if err != nil || fp != r.FP || ctx.Err() != nil {
		return auth
	}
	dialStart := time.Now()
	l, err := n.dialPair(ctx, r)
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
	if err != nil || !l.valid() {
		return auth
	}
	if ctx.Err() != nil {
		return pairIO(ctx, ctx.Err())
	}
	progress.stage("write")
	if progress != nil {
		progress.submitted = true
	}
	if err = l.writeControl(l.control, raw); err != nil {
		return pairIO(ctx, err)
	}
	progress.stage("reply")
	if err = l.control.SetReadDeadline(end); err != nil {
		return pairIO(ctx, err)
	}
	sent := time.Now()
	if tr := l.trace(); tr != nil {
		tr.frame.Store(elapsed(dialStart))
	}
	raw, err = readPairReply(l.control, end, l.trace(), sent, progress)
	if err != nil {
		return replyFailure(ctx, call, raw, err)
	}
	progress.stage("verify")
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
	if guest != nil {
		if len(r.Scopes) != 1 || r.Scopes[0] != "readonly" {
			return auth
		}
		if _, exists := n.out.Peers[alias]; exists {
			return auth
		}
		r.Generation = temporaryGeneration()
		*guest = r
		return nil
	}
	return n.persist(false, alias, r, l.validLocked)
}

func temporaryGeneration() uint64 {
	var b [8]byte
	rand.Read(b[:])
	// The desktop bridge uses exact JSON integers. Reserve the high half
	// for transient grants to prevent stale approvals targeting a later round.
	return binary.BigEndian.Uint64(b[:])&((1<<52)-1) | 1<<52
}

// A complete error frame may race the local EOF deadline. A validated
// timeout is still a timeout. Never accept a grant without the final EOF or
// present an explicit refusal as a transport timeout.
func replyFailure(ctx context.Context, call p.Call, raw []byte, err error) error {
	if raw != nil {
		response, e := call.DecodeResponse(raw)
		if e != nil {
			return auth
		}
		if failure, ok := response["error"].(p.Object); ok {
			if code, valid := p.ErrorCode(failure); valid && code == timeout && pairProgress(ctx) != nil {
				return timeout
			}
			return auth
		}
	}
	return pairIO(ctx, err)
}

func readPairReply(control net.Conn, end time.Time, tr *linkTrace, sent time.Time, progress *PairProgress) ([]byte, error) {
	raw, err := p.ReadControl(control)
	received := time.Now()
	if tr != nil {
		tr.reply.Store(elapsed(sent))
		defer func() { tr.eof.Store(elapsed(received)) }()
	}
	if err != nil {
		return nil, err
	}
	progress.stage("eof")
	// Accept closes this one-shot link after WriteControl returns. Closing
	// first can race yamux's write completion even after we read the reply.
	// Require the end of this single response before committing any trust.
	if until := time.Now().Add(stall); until.Before(end) {
		if err := control.SetReadDeadline(until); err != nil {
			return raw, err
		}
	}
	var extra [1]byte
	n, err := control.Read(extra[:])
	if n != 0 || err == nil {
		return nil, auth
	}
	if err != io.EOF {
		return raw, err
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
		if a.temporary {
			if signal, ok := l.n.gate.(interface{ ApplicationReady(string) }); ok {
				signal.ApplicationReady(a.ID)
			}
		}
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
	if e != nil || l.control.SetWriteDeadline(time.Now().Add(stall)) != nil || l.writeControl(l.control, body) != nil {
		return p.ErrStream
	}
	return err
}
