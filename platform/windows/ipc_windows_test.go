package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"octact/core/app"
	"octact/core/ports"
)

func instance() string { var b [16]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func testIPC(pid int) localIPC {
	return localIPC{verifyServer: func(p ports.PeerIdentity, path string) bool {
		return p.PID == pid && path != ""
	}}
}
func authorize(p ports.PeerIdentity, _ app.LocalRole) bool { return p.PID == os.Getpid() }
func listen(t *testing.T, id string, ep ports.IPCEndpoint) ports.IPCListener {
	t.Helper()
	l, err := testIPC(os.Getpid()).Listen(id, ep)
	if err != nil {
		t.Fatal("Listen", err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

type outcome struct {
	link *app.LocalLink
	err  error
}

func accept(ctx context.Context, l ports.IPCListener, c app.LocalConfig) <-chan outcome {
	out := make(chan outcome, 1)
	go func() {
		conn, err := l.Accept(ctx)
		if err != nil {
			out <- outcome{nil, err}
			return
		}
		s, err := app.ConnectLocal(ctx, conn, c)
		out <- outcome{s, err}
	}()
	return out
}
func links(t *testing.T, id string, ep ports.IPCEndpoint, pause func()) (*app.LocalLink, *app.LocalLink) {
	t.Helper()
	l := listen(t, id, ep)
	server := app.LocalConfig{Link: "A", Instance: id, Endpoint: ep, Role: "daemon", Peer: "cli", Authorize: authorize, Pause: pause}
	out := accept(t.Context(), l, server)
	conn, err := testIPC(os.Getpid()).Dial(t.Context(), id, ep)
	if err != nil {
		t.Fatal("Dial", err)
	}
	client := server
	client.Role, client.Peer = "cli", "daemon"
	a, err := app.ConnectLocal(t.Context(), conn, client)
	b := <-out
	if err != nil || b.err != nil {
		t.Fatal("hello", err, b.err)
	}
	t.Cleanup(func() { a.Close(); b.link.Close() })
	return a, b.link
}

func TestPipeEndpointsAndSaturatedStop(t *testing.T) {
	id := instance()
	api, server := links(t, id, "api", nil)
	admin, manager := links(t, id, "admin", nil)
	var paused atomic.Bool
	stop, _ := links(t, id, "stop", func() { paused.Store(true) })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const req = "0194b1e8-8f2a-7d3c-9c12-4a2b3c4d5e6f"
	a, err := admin.Call(map[string]any{"op": "admin", "verb": "policy", "args": map[string]any{"action": "check"}, "request_id": req})
	if err != nil {
		t.Fatal(err)
	}
	b, err := manager.Accept(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Send(map[string]any{"jsonrpc": "2.0", "id": req, "result": map[string]any{"valid": true}}); err != nil {
		t.Fatal(err)
	}
	if e, err := a.Receive(ctx); err != nil || !e.Terminal {
		t.Fatal(err)
	}
	for i := 0; i < 16; i++ {
		if _, err := api.Call(map[string]any{"op": "hosts", "id": instance()}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := api.Call(map[string]any{"op": "hosts", "id": "full"}); err == nil {
		t.Fatal("17th call")
	}
	start := time.Now()
	if err := stop.Pause(ctx); err != nil || !paused.Load() || time.Since(start) > time.Second {
		t.Fatal("stop", err)
	}
	t.Log("16 pending calls, stop round trip", time.Since(start))
	server.Close()
	select {
	case <-api.Done():
	case <-ctx.Done():
		t.Fatal("read loop leaked")
	}
}

func TestStartupRace(t *testing.T) {
	id := instance()
	var winners atomic.Int32
	var wg sync.WaitGroup
	var ready atomic.Bool
	locks := make(chan ports.InstanceLock, 16)
	for range 16 {
		wg.Go(func() {
			lock, err := app.LocalOwner(t.Context(), testIPC(os.Getpid()), id, func(context.Context) bool { return ready.Load() })
			if err != nil {
				t.Error(err)
				return
			}
			if lock != nil {
				winners.Add(1)
				locks <- lock
				ready.Store(true)
			}
		})
	}
	wg.Wait()
	close(locks)
	for l := range locks {
		if err := l.Release(); err != nil {
			t.Fatal(err)
		}
	}
	if winners.Load() != 1 {
		t.Fatal(winners.Load())
	}
}

func TestStopWhileWriterBlocked(t *testing.T) {
	id := instance()
	api, server := links(t, id, "api", nil)
	var stopped atomic.Bool
	gate, err := app.RegisterIndicator(app.Registration{
		Credentials: ports.IndicatorCreds{Instance: id, Generation: 1}, AdminHeadless: true,
		NoGraphicalSession: func() bool { return true }, SessionDone: t.Context().Done(),
		Probe: func(context.Context) error { return nil }, Emergency: func() { stopped.Store(true) },
	})
	if err != nil {
		t.Fatal(err)
	}
	stop, _ := links(t, id, "stop", gate.Pause)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := gate.Enter(ctx, "peer_1", "log.tail"); err != nil || !gate.Allowed() {
		t.Fatal("closed before stop", err)
	}
	var raw [32]byte
	rand.Read(raw[:])
	payload := map[string]any{"lines": 1, "path": "test", "stream": base64.RawURLEncoding.EncodeToString(raw[:])}
	rpc := map[string]any{"jsonrpc": "2.0", "id": "a", "method": "log.tail", "params": map[string]any{"timeout_ms": 10000, "payload": payload}}
	if _, err := api.Call(map[string]any{"op": "call", "target": "local", "rpc": rpc}); err != nil {
		t.Fatal(err)
	}
	ch, err := server.Accept(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.Send(map[string]any{"op": "stream"}); err != nil {
		t.Fatal(err)
	}
	started, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		line := []byte("{\"line\":\"" + strings.Repeat("x", 8000) + "\"}")
		for i := range 256 {
			if i == 8 {
				close(started)
			}
			if ch.Chunk(line) != nil {
				return
			}
		}
	}()
	select {
	case <-started:
	case <-finished:
		t.Fatal("stream failed")
	case <-ctx.Done():
		t.Fatal("writer did not start")
	}
	select {
	case <-finished:
		t.Fatal("no backpressure")
	case <-time.After(40 * time.Millisecond):
	}
	start := time.Now()
	if err := stop.Pause(ctx); err != nil || !stopped.Load() || gate.Allowed() || time.Since(start) > time.Second {
		t.Fatal("missed stop", err)
	}
	t.Log("blocked writer, stop round trip", time.Since(start))
	api.Close()
	select {
	case <-finished:
	case <-ctx.Done():
		t.Fatal("writer leaked")
	}
}

func TestPipeCloseDrains(t *testing.T) {
	id := instance()
	l := listen(t, id, "api")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	handles := func() uint32 {
		h, err := syscall.GetCurrentProcess()
		if err != nil {
			t.Fatal(err)
		}
		var n uint32
		if ok, _, e := kernel.NewProc("GetProcessHandleCount").Call(uintptr(h), uintptr(unsafe.Pointer(&n))); ok == 0 {
			t.Fatal(e)
		}
		return n
	}
	// Runtime worker threads can be initialized lazily. Measure after warmup
	// and require both loops to signal Done on every individual cycle.
	var before uint32
	var goroutines int
	for i := range 512 {
		if i == 256 {
			runtime.GC()
			before = handles()
			goroutines = runtime.NumGoroutine()
		}
		cfg := app.LocalConfig{Link: "A", Instance: id, Endpoint: "api", Role: "daemon", Peer: "cli", Authorize: authorize}
		out := accept(ctx, l, cfg)
		local := testIPC(os.Getpid())
		var conn ports.IPCConn
		for {
			var err error
			conn, err = local.Dial(ctx, id, "api")
			if err == syscall.Errno(231) && ctx.Err() == nil {
				time.Sleep(time.Millisecond)
				continue
			}
			if err != nil {
				t.Fatal(i, err)
			}
			break
		}
		cfg.Role, cfg.Peer = "cli", "daemon"
		client, err := app.ConnectLocal(ctx, conn, cfg)
		if err != nil {
			t.Fatal(i, err)
		}
		server := <-out
		if server.err != nil {
			t.Fatal(i, server.err)
		}
		if i%2 == 0 {
			client.Close()
		} else {
			server.link.Close()
		}
		select {
		case <-server.link.Done():
		case <-ctx.Done():
			t.Fatal("server leaked")
		}
		select {
		case <-client.Done():
		case <-ctx.Done():
			t.Fatal("client leaked")
		}
	}
	runtime.GC()
	after, active := handles(), runtime.NumGoroutine()
	t.Logf("256 reconnects after 256 warmup cycles: handles %d -> %d, goroutines %d -> %d", before, after, goroutines, active)
	if after > before+16 || active > goroutines+2 {
		t.Fatal("unbounded resources")
	}
}
