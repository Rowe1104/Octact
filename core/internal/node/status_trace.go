package node

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptrace"
	"time"

	"octact/core/internal/statusdiag"
	"octact/core/internal/transport"
)

type timingKey struct{}
type connectionTiming struct {
	accept, http time.Time
	path         peerPath
	id           int64
}

// Retain timestamps on the connection context, not in a global connection map.
// The same Accept may precede several requests on a pooled stream.
func timedPeerContext(ctx context.Context, c net.Conn) context.Context {
	ctx = peerConnContext(ctx, c)
	if !statusdiag.Enabled() {
		return ctx
	}
	v := connectionTiming{http: time.Now(), id: statusdiag.Next()}
	switch conn := c.(type) {
	case *tls.Conn:
		if transport.IsMesh(conn.NetConn()) {
			v.path = mesh
			v.accept, _ = transport.MeshTiming(conn.NetConn())
			// A connection may close before a status handler ever runs.
			_, tr := statusdiag.Begin(ctx, "socket")
			if !v.accept.IsZero() {
				tr.At("accepted", v.accept, v.id)
			}
			tr.At("handoff", v.http, v.id)
		}
	case *directStream:
		v.path = direct
	}
	return context.WithValue(ctx, timingKey{}, v)
}

func traceRequest(req *http.Request, t *statusdiag.Trace) *http.Request {
	hooks := &httptrace.ClientTrace{
		GetConn: func(string) { t.Mark("get") },
		GotConn: func(info httptrace.GotConnInfo) {
			var id int64
			if conn, ok := info.Conn.(*tls.Conn); ok {
				_, id = transport.MeshTiming(conn.NetConn())
			}
			if stream, ok := info.Conn.(*directStream); ok && stream.Stream != nil {
				t.Value("stream", int64(stream.StreamID()))
			}
			if info.Reused {
				t.Value("reused", id)
			} else {
				t.Value("got", id)
			}
		},
		WroteRequest:         func(info httptrace.WroteRequestInfo) { t.Result("written", info.Err) },
		GotFirstResponseByte: func() { t.Mark("first") },
	}
	return req.WithContext(httptrace.WithClientTrace(req.Context(), hooks))
}
