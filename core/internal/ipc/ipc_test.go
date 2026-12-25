package ipc

import (
	"bytes"
	"context"

	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

const (
	testID = "0123456789abcdef0123456789abcdef"
	reqID  = "0194b1e8-8f2a-7d3c-9c12-4a2b3c4d5e6f"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func TestFrame(t *testing.T) {
	for _, f := range []Frame{
		{KindBinary, 0x1020304, make([]byte, MaxBinary)}, {KindEnd, 1, nil},
		{KindJSON, 0, []byte(`{"op":"ping"}` + strings.Repeat(" ", MaxJSON-13))},
	} {
		var buf bytes.Buffer
		check(t, WriteFrame(&buf, f))
		if binary.BigEndian.Uint32(buf.Bytes()) != uint32(len(f.Body)) || buf.Bytes()[4] != byte(f.Kind) || binary.BigEndian.Uint32(buf.Bytes()[5:]) != f.Channel {
			t.Fatal("header")
		}
		got, err := ReadFrame(&buf)
		check(t, err)
		if got.Kind != f.Kind || got.Channel != f.Channel || !bytes.Equal(got.Body, f.Body) {
			t.Fatal("roundtrip")
		}
	}
	for _, bad := range []struct {
		k byte
		n uint32
	}{{1, 0}, {1, MaxJSON + 1}, {1, ^uint32(0)}, {2, 0}, {2, MaxBinary + 1}, {3, 1}, {4, 0}} {
		var b [9]byte
		binary.BigEndian.PutUint32(b[:], bad.n)
		b[4] = bad.k
		if _, err := ReadFrame(bytes.NewReader(b[:])); err == nil || errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatal("body read", bad)
		}
	}
	for _, bad := range []string{
		"\xef\xbb\xbf{}", "\xff", `{}`, `{"op":"ping","op":"ping"}`, `{"op":"ping","n":1}`, `{"op":"ping"}[]`,
		`{"op":"hosts","id":"\ud800"}`, `{"op":"watch","id":"\ufffd"}`,
		`{"op":"admin","verb":"inspect","args":{"extra":1},"request_id":"` + reqID + `"}`,
		`{"op":"pause","bad":` + strings.Repeat("[", 33) + strings.Repeat("]", 33) + "}",
		`{"op":"blob","bytes":1e999,"sha256":""}`, `{"op":"visible","generation":-1}`,
	} {
		if WriteFrame(io.Discard, Frame{KindJSON, 1, []byte(bad)}) == nil {
			t.Fatal("accepted invalid json")
		}
	}
}
func FuzzIPCFrame(f *testing.F) {
	var b bytes.Buffer
	if err := WriteFrame(&b, Frame{KindJSON, 0, []byte(`{"op":"ping"}`)}); err != nil {
		f.Fatal(err)
	}
	f.Add(b.Bytes())
	f.Add([]byte{0, 0, 0, 0, 3, 0, 0, 0, 1})
	f.Fuzz(func(t *testing.T, b []byte) {
		r := bytes.NewReader(b)
		x, err := ReadFrame(r)
		if err != nil {
			return
		}
		var buf bytes.Buffer
		check(t, WriteFrame(&buf, x))
		if !bytes.Equal(buf.Bytes(), b[:len(b)-r.Len()]) {
			t.Fatal("noncanonical frame")
		}
	})
}

// net.Pipe is an in-memory rendezvous, with no socket or network listener.
type memory struct {
	net.Conn
	ep ports.IPCEndpoint
}

func (c memory) Endpoint() ports.IPCEndpoint { return c.ep }
func (memory) Peer() ports.PeerIdentity {
	return ports.PeerIdentity{Verified: true, AccountID: "local", PID: 11, SessionID: 7}
}
func configs(ep ports.IPCEndpoint) (Config, Config) {
	a := Config{Link: LinkA, Endpoint: ep, Instance: testID, Role: RoleCLI, Peer: RoleDaemon, Authorize: func(p ports.PeerIdentity, _ Role) bool { return p.AccountID == "local" }}
	b := a
	b.Role, b.Peer = a.Peer, a.Role
	return a, b
}
func pair(t *testing.T, a, b Config) (*Mux, *Mux) {
	t.Helper()
	x, y := net.Pipe()
	type result struct {
		m   *Mux
		err error
	}
	out := make(chan result, 1)
	go func() { s, e := Open(t.Context(), memory{y, b.Endpoint}, b); out <- result{s, e} }()
	c, err := Open(t.Context(), memory{x, a.Endpoint}, a)
	d := <-out
	check(t, err)
	check(t, d.err)
	t.Cleanup(func() { c.Close(); d.m.Close() })
	return c, d.m
}
func waitDone(t *testing.T, m *Mux) {
	t.Helper()
	select {
	case <-m.Done():
	case <-time.After(time.Second):
		t.Fatal("live loop after disconnect")
	}
}
func TestWireViolationsClose(t *testing.T) {
	for _, f := range []Frame{
		{KindJSON, 1, []byte(`{"op":"watch","id":"x"}`)},
		{KindJSON, 1, []byte(`{"op":"visible","generation":3}`)},
		{KindJSON, 2, []byte(`{"op":"hosts","id":"x"}`)},
		{KindJSON, 0, []byte(`{"op":"pause"}`)},
		{KindEnd, 1, nil},
	} {
		a, b := configs("api")
		a.Role = RoleMCP
		b.Peer = RoleMCP
		client, s := pair(t, a, b)
		if _, err := client.Call(Object{"op": "watch", "id": "watch"}); err == nil {
			t.Fatal("watch granted")
		}
		check(t, WriteFrame(client.conn, f))
		waitDone(t, s)
		waitDone(t, client)
	}
	a, b := configs("api")
	c, s := pair(t, a, b)
	_, err := c.Call(Object{"op": "hosts", "id": "i"})
	check(t, err)
	check(t, WriteFrame(c.conn, Frame{KindJSON, 1, []byte(`{"op":"hosts","id":"i"}`)}))
	waitDone(t, s)
}
func TestConcurrentChannelsAndCancel(t *testing.T) {
	a, b := configs("api")
	c, s := pair(t, a, b)
	var wg sync.WaitGroup
	for i := range MaxInFlight {
		wg.Go(func() {
			id := string(rune('a' + i))
			ch, err := c.Call(Object{"op": "hosts", "id": id})
			if err != nil {
				t.Error(err)
				return
			}
			e, err := ch.Receive(t.Context())
			if err != nil || !e.Terminal || e.Message["id"] != id {
				t.Error("wrong reply", err)
			}
		})
	}
	batch := make([]*Channel, MaxInFlight)
	for i := range batch {
		ch, err := s.Accept(t.Context())
		check(t, err)
		batch[i] = ch
	}
	if _, err := c.Call(Object{"op": "hosts", "id": "q"}); err == nil {
		t.Fatal("overflow")
	}
	for i := len(batch) - 1; i >= 0; i-- {
		ch := batch[i]
		check(t, ch.Send(Object{"jsonrpc": "2.0", "id": ch.id, "result": Object{"items": []any{}}}))
	}
	wg.Wait()
	if _, err := c.Call(Object{"op": "hosts", "id": "a"}); err == nil {
		t.Fatal("id reused")
	}
	x, err := c.Call(Object{"op": "hosts", "id": "z"})
	check(t, err)
	y, err := s.Accept(t.Context())
	check(t, err)
	check(t, x.Send(Object{"op": "cancel"}))
	<-y.Context().Done()
	if x.Send(Object{"op": "cancel"}) == nil {
		t.Fatal("duplicate cancel")
	}
	check(t, y.Send(Object{"jsonrpc": "2.0", "id": "z", "result": Object{"items": []any{}}}))
	e, err := x.Receive(t.Context())
	check(t, err)
	if !e.Terminal {
		t.Fatal("missing cancel terminal")
	}
}
func request(method string, p Object) Object {
	return Object{"op": "call", "target": "local", "rpc": Object{"jsonrpc": "2.0", "id": "a", "method": method, "params": Object{"timeout_ms": 10000, "payload": p}}}
}
func transferPair(t *testing.T, method string, p Object) (*Channel, *Channel) {
	a, b := configs("api")
	c, s := pair(t, a, b)
	x, err := c.Call(request(method, p))
	check(t, err)
	y, err := s.Accept(t.Context())
	check(t, err)
	return x, y
}
func TestCaptureVerification(t *testing.T) {
	token, err := GenerateNonce()
	check(t, err)
	x, y := transferPair(t, "gui.capture", Object{"window": "w1", "stream": token})
	data := bytes.Repeat([]byte{42}, MaxBinary)
	h := sha256.Sum256(data)
	digest := hex.EncodeToString(h[:])
	if y.Send(Object{"op": "blob", "bytes": MaxCaptureBlob + 1, "sha256": digest}) == nil {
		t.Fatal("oversize")
	}
	check(t, y.Send(Object{"op": "blob", "bytes": len(data), "sha256": digest}))
	check(t, y.Chunk(data))
	check(t, y.End())
	for range 2 {
		e, err := x.Receive(t.Context())
		check(t, err)
		if e.Data != nil || e.Capture != nil {
			t.Fatal("early release")
		}
	}
	result := Object{"mime": "image/jpeg", "logical_width": 1280, "logical_height": 720, "scale_factor": 1, "bytes": len(data), "sha256": digest}
	check(t, y.Send(Object{"jsonrpc": "2.0", "id": "a", "result": result}))
	e, err := x.Receive(t.Context())
	check(t, err)
	if !e.Terminal || !bytes.Equal(e.Capture, data) {
		t.Fatal("missing capture")
	}
	for _, wrong := range [][]byte{data[:5], make([]byte, len(data))} {
		x, y = transferPair(t, "gui.capture", Object{"window": "w1", "stream": token})
		check(t, y.Send(Object{"op": "blob", "bytes": len(data), "sha256": digest}))
		check(t, WriteFrame(y.m.conn, Frame{KindBinary, 1, wrong}))
		check(t, WriteFrame(y.m.conn, Frame{KindEnd, 1, nil}))
		waitDone(t, x.m)
		waitDone(t, y.m)
		if x.transfer.capture != nil {
			t.Fatal("retained partial capture")
		}
	}
}

func TestTimers(t *testing.T) {
	t.Run("handshake", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			x, y := net.Pipe()
			defer y.Close()
			a, _ := configs("api")
			start := time.Now()
			if _, err := Open(t.Context(), memory{x, "api"}, a); err != ErrTimeout || time.Since(start) != 3*time.Second {
				t.Fatal(err)
			}
		})
	})
	t.Run("heartbeat", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			x, y := net.Pipe()
			defer y.Close()
			_, b := configs("api")
			go func() {
				nonce, _ := GenerateNonce()
				raw, _ := EncodeHello(HelloMessage{1, testID, RoleCLI, 0, nonce})
				_ = WriteFrame(y, Frame{KindJSON, 0, raw})
				_, _ = ReadFrame(y)
			}()
			s, err := Open(t.Context(), memory{x, "api"}, b)
			check(t, err)
			start := time.Now()
			for i := 1; i <= 2; i++ {
				f, err := ReadFrame(y)
				check(t, err)
				if string(f.Body) != `{"op":"ping"}` || time.Since(start) != time.Duration(i)*5*time.Second {
					t.Fatal("ping")
				}
			}
			<-s.Done()
			if time.Since(start) != 15*time.Second {
				t.Fatal(time.Since(start))
			}
		})
	})
	t.Run("backpressure", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			token, _ := GenerateNonce()
			x, y := transferPair(t, "log.tail", Object{"path": "test", "lines": 1, "stream": token})
			check(t, y.Send(Object{"op": "stream"}))
			_, err := x.Receive(t.Context())
			check(t, err)
			line, _ := protocol.EncodeLogLine("line")
			for range StreamQueueChunks + 1 {
				check(t, y.Chunk(line))
			}
			synctest.Wait()
			if len(x.queue) != 4 {
				t.Fatal("queue size")
			}
			start := time.Now()
			<-x.m.Done()
			<-y.m.Done()
			if time.Since(start) != 10*time.Second {
				t.Fatal(time.Since(start))
			}
		})
	})
}

type busy struct{ ports.LocalIPC }

func (busy) AcquireLock(string) (ports.InstanceLock, bool, error) { return nil, false, nil }
func TestWaitBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		l, err := StartOrWait(t.Context(), busy{}, testID, func(context.Context) bool { return false })
		if err != context.DeadlineExceeded || l != nil || time.Since(start) != 5*time.Second {
			t.Fatal(err)
		}
	})
}

func TestSyncAndStreamOrdering(t *testing.T) {
	token, _ := GenerateNonce()
	sum := sha256.Sum256(nil)
	digest := hex.EncodeToString(sum[:])
	req := request("sync.apply", Object{"root": "/srv/demo", "revision": strings.Repeat("0", 64), "changes": []any{}, "stream": token, "bytes": 0, "sha256": digest})
	req["rpc"].(Object)["params"].(Object)["request_id"] = reqID
	a, b := configs("api")
	c, s := pair(t, a, b)
	x, err := c.Call(req)
	check(t, err)
	y, err := s.Accept(t.Context())
	check(t, err)
	if x.Send(Object{"op": "blob", "bytes": 1, "sha256": digest}) == nil || y.Send(Object{"op": "blob", "bytes": 0, "sha256": digest}) == nil {
		t.Fatal("unbound blob")
	}
	check(t, x.Send(Object{"op": "blob", "bytes": 0, "sha256": digest}))
	check(t, x.End())
	if x.End() == nil {
		t.Fatal("double EOF")
	}
	_, err = y.Receive(t.Context())
	check(t, err)
	end, err := y.Receive(t.Context())
	check(t, err)
	if !end.End {
		t.Fatal("missing EOF")
	}
	check(t, y.Send(Object{"jsonrpc": "2.0", "id": "a", "result": Object{"matched": []any{}, "revision": strings.Repeat("0", 64)}}))
	e, err := x.Receive(t.Context())
	check(t, err)
	if !e.Terminal {
		t.Fatal("sync result")
	}

	x, y = transferPair(t, "log.tail", Object{"path": "test", "lines": 1, "stream": token})
	check(t, y.Send(Object{"op": "stream"}))
	opening, err := x.Receive(t.Context())
	check(t, err)
	if opening.Message["op"] != "stream" {
		t.Fatal("missing stream opener")
	}
	check(t, x.End())
	line, _ := protocol.EncodeLogLine("line")
	check(t, y.Chunk(line))
	check(t, y.End())
	if y.Chunk(line) == nil {
		t.Fatal("trailing stream data")
	}
	chunk, err := x.Receive(t.Context())
	check(t, err)
	if !bytes.Equal(chunk.Data, line) {
		t.Fatal("wrong stream payload")
	}
	end, err = x.Receive(t.Context())
	check(t, err)
	if !end.End {
		t.Fatal("stream missing EOF")
	}
}

func TestChallengeMismatch(t *testing.T) {
	for _, kind := range []LinkKind{LinkB, LinkC} {
		a, _ := configs("")
		a.Role = RoleDaemon
		a.Peer = RoleAgent
		a.Link = kind
		a.Generation = 1
		a.Session = &Session{}
		if kind == LinkC {
			a.Peer = RoleGUI
			a.PrivateNonce, _ = GenerateNonce()
		}
		x, y := net.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer y.Close()
			if kind == LinkB {
				_, _ = ReadFrame(y)
			}
			nonce, _ := GenerateNonce()
			b, _ := EncodeHello(HelloMessage{1, testID, a.Peer, 1, nonce})
			_ = WriteFrame(y, Frame{KindJSON, 0, b})
		}()
		if _, err := Open(t.Context(), memory{x, ""}, a); err != ErrAuth {
			t.Fatal(err)
		}
		<-done
		if a.Session.Ready(1) || a.Session.claim(1) {
			t.Fatal("generation recycled")
		}
	}
}
