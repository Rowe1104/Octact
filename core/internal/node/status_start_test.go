package node

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/transport"
)

// Use the real status dispatcher, TLS pin and HTTP exchange, all inside the
// virtual clock. Neither the LAN nor the mesh dial can leave the process.
func statusFixture(t *testing.T) (*Engine, config.Host, func(context.Context, config.Host) (net.Conn, error)) {
	t.Helper()
	e := New(fixture{}, t.TempDir(), "test")
	e.snapshot = func() string { return "" }
	open := func(dir string) *config.Store {
		store, err := config.Open(fixture{}, dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Close() })
		return store
	}
	e.store = open(e.dir)
	t.Cleanup(e.clearPeerPools)
	peer := open(t.TempDir())
	cfg := peer.Settings()
	h := config.Host{Alias: "lab", NodeID: cfg.NodeID, Token: cfg.Token, LANAddr: "127.0.0.1:1234", MeshName: "test", MeshSecret: config.Secret(), MeshIP: "10.79.67.1"}
	if err := e.store.Put(h); err != nil {
		t.Fatal(err)
	}
	e.dialer = &transport.PeerDialer{LANDial: func(context.Context, string) (net.Conn, error) {
		return nil, net.ErrClosed
	}}
	return e, h, func(ctx context.Context, target config.Host) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			conn := tls.Server(server, &tls.Config{Certificates: []tls.Certificate{peer.Certificate()}})
			req, err := http.ReadRequest(bufio.NewReader(conn))
			if err != nil {
				return
			}
			defer req.Body.Close()
			if req.Header.Get("Authorization") != "Bearer "+cfg.Token {
				fmt.Fprint(conn, "HTTP/1.1 401 Unauthorized\r\nContent-Length: 0\r\n\r\n")
				return
			}
			body := fmt.Sprintf(`{"node_id":%q}`, cfg.NodeID)
			fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
		}()
		return client, nil
	}
}

func TestNamedStatusColdMesh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, h, dial := statusFixture(t)
		start := time.Now()
		ready := start.Add(7 * time.Second)
		var dials atomic.Int32
		var joins int
		e.dialer.PrepareMesh = func(ctx context.Context, target config.Host) error {
			joins++
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Until(ready)):
				return nil
			}
		}
		e.dialer.MeshDial = func(ctx context.Context, target config.Host) (net.Conn, error) {
			dials.Add(1)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Until(ready) + time.Second):
				return dial(ctx, target)
			}
		}
		for range 2 {
			v, err := e.dispatch(t.Context(), "mcp", "host_status", []byte(`{"host":"lab"}`))
			t.Logf("status after %v, dials=%d, err=%v", time.Since(start), dials.Load(), err)
			if err != nil || v.(Status).NodeID != h.NodeID || time.Since(start) != 8*time.Second {
				t.Fatal("unexpected status")
			}
		}
		if dials.Load() != 2 || joins != 1 {
			t.Fatal("unexpected dial or join count")
		}
	})
}

func TestNamedStatusIsolationAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, fast, dial := statusFixture(t)
		slow := fast
		slow.LANAddr = "127.0.0.1:4321"
		slow.NodeID, slow.Alias, slow.MeshIP = config.NodeID([]byte("slow")), "slow", "10.79.67.2"
		if err := e.store.Put(slow); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		joining := make(chan struct{})
		e.dialer.PrepareMesh = func(ctx context.Context, h config.Host) error {
			if h.NodeID != slow.NodeID {
				t.Error("unexpected mesh preparation")
				return net.ErrClosed
			}
			close(joining)
			<-ctx.Done()
			return ctx.Err()
		}
		e.dialer.LANDial = func(ctx context.Context, addr string) (net.Conn, error) {
			if addr == fast.LANAddr {
				return dial(ctx, fast)
			}
			return nil, net.ErrClosed
		}
		e.dialer.MeshDial = func(context.Context, config.Host) (net.Conn, error) {
			t.Error("unexpected mesh dial")
			return nil, net.ErrClosed
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := e.dispatch(ctx, "mcp", "host_status", []byte(`{"host":"slow"}`))
			done <- err
		}()
		<-joining
		v, err := e.dispatch(t.Context(), "mcp", "host_status", []byte(`{"host":"lab"}`))
		if err != nil || v.(Status).NodeID != fast.NodeID {
			t.Fatal("LAN blocked by mesh join", err)
		}
		cancel()
		if err := <-done; err != errOffline || time.Since(start) != 0 {
			t.Fatal("cancellation delayed", err, time.Since(start))
		}
	})
}

func TestNamedStatusLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, h, dial := statusFixture(t)
		e.dialer.LANDial = nil
		var joins int
		e.dialer.PrepareMesh = func(ctx context.Context, _ config.Host) error {
			joins++
			<-ctx.Done() // No target route. Still let a real dial decide.
			return nil
		}
		var dials atomic.Int32
		e.dialer.MeshDial = func(ctx context.Context, target config.Host) (net.Conn, error) {
			dials.Add(1)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		check := func(ctx context.Context, elapsed time.Duration, count int32) {
			t.Helper()
			start := time.Now()
			_, err := e.dispatch(ctx, "mcp", "host_status", []byte(`{"host":"lab"}`))
			if err != errOffline || time.Since(start) != elapsed || dials.Load() != count {
				t.Fatal(err, time.Since(start), dials.Load())
			}
		}
		short, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		check(short, time.Second, 0)
		check(t.Context(), 17*time.Second, 1)
		check(t.Context(), 5*time.Second, 2)
		if joins != 2 {
			t.Fatal("repeated cold wait", joins)
		}
		e.clearPeerPools()
		h.Token = config.Secret()
		if err := e.store.Put(h); err != nil {
			t.Fatal(err)
		}
		e.dialer.MeshDial = dial
		_, err := e.dispatch(t.Context(), "mcp", "host_status", []byte(`{"host":"lab"}`))
		if err != errAuth {
			t.Fatal("missing route must not suppress authentication", err)
		}
	})
}

func TestNamedStatusDoesNotPrepareOnOtherProbesOrLANAuthFailure(t *testing.T) {
	e, h, _ := adaptivePair(t, nil)
	h.Alias = "lab"
	e.dialer.PrepareMesh = func(context.Context, config.Host) error {
		t.Fatal("unexpected join")
		return nil
	}
	lanDial := e.dialer.LANDial
	e.dialer.LANDial = func(context.Context, string) (net.Conn, error) { return nil, net.ErrClosed }
	if _, path, err := e.remoteStatus(t.Context(), h); err != nil || path != "easytier" {
		t.Fatal(path, err)
	}
	e.dialer.LANDial = lanDial
	h.Token = config.Secret()
	if err := e.store.Put(h); err != nil {
		t.Fatal(err)
	}
	_, err := e.dispatch(t.Context(), "mcp", "host_status", []byte(`{"host":"lab"}`))
	if err != errAuth {
		t.Fatal(err)
	}
}
