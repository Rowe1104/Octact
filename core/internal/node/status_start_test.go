package node

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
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
func statusFixture(t *testing.T, beforeBody ...func()) (*Engine, config.Host, func(context.Context, config.Host) (net.Conn, error)) {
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
			// Drain TLS close_notify even while the response body is delayed.
			// net.Pipe has no socket buffer.
			go io.Copy(io.Discard, conn)
			if req.Header.Get("Authorization") != "Bearer "+cfg.Token {
				fmt.Fprint(conn, "HTTP/1.1 401 Unauthorized\r\nContent-Length: 0\r\n\r\n")
				return
			}
			body := fmt.Sprintf(`{"node_id":%q}`, cfg.NodeID)
			fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: %d\r\n\r\n", len(body))
			for _, wait := range beforeBody {
				wait()
			}
			fmt.Fprint(conn, body)
		}()
		return client, nil
	}
}

func TestNamedStatusSharesColdDeadline(t *testing.T) {
	// Opening times approximate the field observations. Completion after
	// the previous cutoff is synthetic; an acquired connection is not proof
	// that the peer will deliver a complete, authenticated response.
	for _, tc := range []struct {
		name                       string
		join, connect, body, total int // virtual milliseconds
		wantErr                    error
	}{
		{"route-seen", 8131, 6000, 300, 14431, nil},
		{"late-open", 13000, 2500, 200, 15700, nil},
		{"service-cold", 3560, 9000, 250, 12810, nil},
		{"body-after-headers", 8857 + 1500, 4954, 250, 15561, nil},
		{"body-over-deadline", 12000, 4954, 250, 17000, errOffline},
		{"open-over-deadline", 18000, 0, 0, 17000, errOffline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var responses atomic.Int32
				done := make(chan struct{})
				defer close(done)
				e, h, dial := statusFixture(t, func() {
					responses.Add(1)
					select {
					case <-time.After(time.Duration(tc.body) * time.Millisecond):
					case <-done:
					}
				})
				wait := func(ctx context.Context, ms int) error {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(time.Duration(ms) * time.Millisecond):
						return nil
					}
				}
				e.dialer.PrepareMesh = func(ctx context.Context, _ config.Host) (bool, error) {
					return true, wait(ctx, tc.join)
				}
				e.dialer.MeshDial = func(ctx context.Context, target config.Host) (net.Conn, error) {
					if err := wait(ctx, tc.connect); err != nil {
						return nil, err
					}
					return dial(ctx, target)
				}
				start := time.Now()
				v, err := e.dispatch(t.Context(), "mcp", "host_status", []byte(`{"host":"lab"}`))
				elapsed := time.Since(start)
				t.Logf("elapsed=%v responses=%d err=%v", elapsed, responses.Load(), err)
				if elapsed != time.Duration(tc.total)*time.Millisecond || err != tc.wantErr || err == nil && v.(Status).NodeID != h.NodeID {
					t.Fatal("unexpected cold status")
				}
				if tc.connect > 0 && responses.Load() != 1 {
					t.Fatal("missing or replayed request")
				}
			})
		})
	}
}

func TestNamedStatusColdMesh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, h, dial := statusFixture(t)
		start := time.Now()
		ready := start.Add(7 * time.Second)
		var dials atomic.Int32
		var joins int
		e.dialer.PrepareMesh = func(ctx context.Context, target config.Host) (bool, error) {
			joins++
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(time.Until(ready)):
				return true, nil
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
		e.dialer.PrepareMesh = func(ctx context.Context, h config.Host) (bool, error) {
			if h.NodeID != slow.NodeID {
				t.Error("unexpected mesh preparation")
				return false, net.ErrClosed
			}
			close(joining)
			<-ctx.Done()
			return false, ctx.Err()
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
		e.dialer.PrepareMesh = func(ctx context.Context, _ config.Host) (bool, error) {
			joins++
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(1500 * time.Millisecond):
				return true, nil // No target route. Still let a real dial decide.
			}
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
	e.dialer.PrepareMesh = func(context.Context, config.Host) (bool, error) {
		t.Fatal("unexpected join")
		return false, nil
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
