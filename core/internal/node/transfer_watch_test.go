package node

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
	"octact/core/internal/transport"
)

func TestTransferProgressResetsIdleBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		interrupted := false
		ctx, w := watchTransfer(t.Context(), transferIdle, func() { interrupted = true })
		defer w.stop()
		src := watchedBody{io.NopCloser(bytes.NewReader([]byte("abc"))), w}
		dst := watchedWriter{io.Discard, w}
		for i := range 6 {
			time.Sleep(transferIdle * 3 / 4)
			var n int
			var e error
			if i%2 == 0 {
				n, e = src.Read(make([]byte, 1))
			} else {
				n, e = dst.Write([]byte("a"))
			}
			if n != 1 || e != nil || ctx.Err() != nil {
				t.Fatalf("progress %d aborted: %v", i, ctx.Err())
			}
		}
		time.Sleep(transferIdle + time.Second)
		synctest.Wait()
		if context.Cause(ctx) != protocol.ErrTimeout || !interrupted {
			t.Fatal("stalled stream not interrupted")
		}
	})
}

func TestTransferCancellationStopsTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		parent, cancel := context.WithCancel(t.Context())
		ctx, w := watchTransfer(parent, transferIdle, func() { t.Error("interrupt after cancellation") })
		cancel()
		w.stop()
		time.Sleep(2 * transferIdle)
		if context.Cause(ctx) != context.Canceled {
			t.Fatalf("cause: %v", context.Cause(ctx))
		}
	})
}
func TestTransferFailedDialReportsTransportError(t *testing.T) {
	_, client, _ := launch(t)
	peer, remote, shutdown := launch(t)
	code := callJSON(t, remote, "connection_code", map[string]any{})["code"].(string)
	callJSON(t, client, "hosts_add", map[string]any{"alias": "dst", "code": code})
	shutdown()
	<-peer.Done()
	path := filepath.Join(t.TempDir(), "中文 & 286")
	if err := os.WriteFile(path, make([]byte, 256<<10), 0600); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"from_path": path, "to_host": "dst", "to_path": path + ".out"})
	if _, err := client.Call(t.Context(), "cli", "fs_transfer", raw); err == nil || err.Error() != protocol.ErrUnreachable.Error() {
		t.Fatalf("dial error masked by pipe failure: %v", err)
	}
}

func TestTransferCancelInFlightDial(t *testing.T) {
	for _, stage := range []string{"mesh", "handshake"} {
		t.Run(stage, func(t *testing.T) {
			e, _, _ := launch(t)
			started, released := make(chan struct{}), make(chan struct{})
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			e.dialer = &transport.PeerDialer{MeshDial: func(ctx context.Context, _ config.Host) (net.Conn, error) {
				if stage == "mesh" {
					close(started)
					select {
					case <-ctx.Done():
					case <-t.Context().Done():
					}
					close(released)
					return nil, context.Canceled
				}
				go func() {
					buf := make([]byte, 4096)
					b.Read(buf)
					close(started)
					io.Copy(io.Discard, b)
					close(released)
				}()
				return a, nil
			}}
			h := config.Host{NodeID: "unit", LANAddr: "127.0.0.1:12345", MeshName: "test", MeshSecret: "test", MeshIP: "10.79.67.2"}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { _, _, err := e.remoteStatus(ctx, h); done <- err }()
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("dial did not start")
			}
			cancel()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("unexpected success")
				}
			case <-time.After(time.Second):
				t.Fatal("request blocked")
			}
			select {
			case <-released:
			case <-time.After(time.Second):
				t.Fatal("request returned but connection attempt is still running")
			}
		})
	}
}

func TestTransferEOFEndsIdleWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		parent, cancel := context.WithCancel(t.Context())
		defer cancel()
		ctx, w := watchTransfer(parent, transferIdle, func() { t.Error("interrupted commit") })
		defer w.stop()
		r := watchedBody{io.NopCloser(bytes.NewReader([]byte("done"))), w}
		if _, err := io.ReadAll(r); err != nil {
			t.Fatal(err)
		}
		time.Sleep(transferIdle * 2)
		synctest.Wait()
		if ctx.Err() != nil {
			t.Fatal("idle timeout while waiting for commit")
		}
		cancel()
		if ctx.Err() != context.Canceled {
			t.Fatal("commit no longer cancellable")
		}
	})
}

type downloadWriter struct {
	*httptest.ResponseRecorder
	cancel  context.CancelFunc
	delay   time.Duration
	expired chan struct{}
}

func (w *downloadWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.cancel() // the peer has finished sending its request
	select {
	case <-w.expired:
		return 0, os.ErrDeadlineExceeded
	case <-time.After(w.delay):
		return w.ResponseRecorder.Write(p)
	}
}

func (w *downloadWriter) SetWriteDeadline(when time.Time) error {
	if !when.After(time.Now()) {
		close(w.expired)
	}
	return nil
}

// A peer can half-close its request and either keep reading or disappear.
func TestTransferGETAfterRequestHalfClose(t *testing.T) {
	for _, tc := range []struct {
		name        string
		delay       time.Duration
		wantTimeout bool
	}{{"stalled", transferIdle + time.Second, true}, {"reading", transferIdle * 2 / 3, false}} {
		t.Run(tc.name, func(t *testing.T) {
			e := New(fixture{}, t.TempDir(), "test")
			p := filepath.Join(t.TempDir(), "source")
			if err := os.WriteFile(p, make([]byte, 1<<16), 0600); err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				conn, peer := net.Pipe()
				defer conn.Close()
				defer peer.Close()
				ctx, cancel := context.WithCancel(peerConnContext(t.Context(), conn))
				defer cancel()
				req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/v2/stream/fs?path="+url.QueryEscape(p), nil)
				w := &downloadWriter{httptest.NewRecorder(), cancel, tc.delay, make(chan struct{})}
				e.handleStreamFS(w, req)
				if closed := conn.SetWriteDeadline(time.Time{}) != nil; closed != tc.wantTimeout {
					t.Fatalf("connection closed = %v, want %v", closed, tc.wantTimeout)
				}
				select {
				case <-w.expired:
					if !tc.wantTimeout {
						t.Fatal("interrupted a progressing response")
					}
				default:
					if tc.wantTimeout {
						t.Fatal("write deadline lost after request cancellation")
					}
					if w.Body.Len() < 1<<16 {
						t.Fatal("short response")
					}
				}
			})
		})
	}
}
