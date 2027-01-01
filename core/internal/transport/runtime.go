package transport

import (
	"context"
	"net"
	"time"

	"octact/core/internal/config"
)

// MeshRuntime is optional. A native build has no supervisor, including
// during settings changes, cold status preparation and standalone stdio.
type MeshRuntime interface {
	Start(bool, MeshConfig)
	StartClient(MeshConfig)
	Connected() bool
	RefreshIdle(config.Host)
	Prime(context.Context, config.Host)
	DataAvailable(context.Context, config.Host) bool
	InboundPath(context.Context, string) string
	Close()
}

type MeshConfig struct {
	Hostname   string
	MeshName   string
	MeshSecret string
	IPv4       string
	RelayPeers []string
}

type preparedStatusKey struct{}

// WithPreparedStatus carries the absolute cutoff through net/http, which
// detaches dial contexts from request deadlines but preserves their values.
// Only the cold status request has already observed the target route.
func WithPreparedStatus(ctx context.Context) context.Context {
	until, ok := ctx.Deadline()
	if !ok {
		return ctx
	}
	return context.WithValue(ctx, preparedStatusKey{}, until)
}

// IsMesh identifies a connection accepted by the virtual listener.
func IsMesh(c net.Conn) bool { _, ok := c.(*clientConn); return ok }

// MeshTiming identifies a virtual connection without exposing either endpoint.
func MeshTiming(c net.Conn) (time.Time, int64) {
	if v, ok := c.(*clientConn); ok {
		return v.accepted, v.dialID
	}
	return time.Time{}, 0
}

type clientConn struct {
	net.Conn
	accepted time.Time
	dialID   int64
	release  func()
}

func (c *clientConn) Close() error {
	err := c.Conn.Close()
	c.release()
	return err
}
