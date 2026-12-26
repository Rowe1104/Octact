package transport

import (
	"context"
	"fmt"
	"net"
	p "octact/core/internal/protocol"
	"testing"
	"time"
)

// Use real leaves and sockets. A successful TLS connection with the
// wrong pin must never start a probe against the next endpoint.
func TestRuntimeEndpoints(t *testing.T) {
	f := setup(t)
	f.pair()
	f.ga.route.Store(true)
	other := setup(t)
	spare, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	dead := spare.Addr().String()
	spare.Close()
	live := f.ln.Addr().String()
	bad := other.ln.Addr().String()
	peer := f.a.Peers(false)["bench"]
	set := func(eps ...string) {
		f.a.mu.Lock()
		defer f.a.mu.Unlock()
		peer.Endpoints = eps
		f.a.out.Peers["bench"] = peer
		f.a.routes = nil
	}
	set(dead, live)
	a, b := f.connect()
	a.Close()
	b.Close()
	if f.a.candidates(peer)[0] != live {
		t.Fatal("success not preferred")
	}
	t.Log("first endpoint refused; second mTLS success and preferred")
	f.a.remember(peer.FP, dead, time.Millisecond)
	f.a.remember(peer.FP, live, 100*time.Millisecond)
	if f.a.candidates(peer)[0] != dead {
		t.Fatal("latency ignored")
	}
	a, b = f.connect()
	a.Close()
	b.Close()
	if f.a.candidates(peer)[0] != live {
		t.Fatal("failed route retained priority")
	}
	t.Log("lower measured latency selected, connection failure switched to reachable peer")
	set(bad, live)
	rejected := other.accept()
	if _, err := f.a.Connect(t.Context(), "bench"); err != auth {
		t.Fatal("pin mismatch", err)
	}
	if (<-rejected).err == nil {
		t.Fatal("untrusted TLS")
	}
	f.ln.SetDeadline(time.Now().Add(100 * time.Millisecond))
	c, err := f.ln.AcceptTCP()
	if err == nil {
		c.Close()
		t.Fatal("fell back after identity failure")
	}
	if e, ok := err.(net.Error); !ok || !e.Timeout() {
		t.Fatal(err)
	}
	t.Log("different TLS leaf ERR_AUTH_FAILED, no fallback TCP connection")
}

func TestRuntimeScopeBeforeStream(t *testing.T) {
	f := setup(t)
	f.pair()
	f.a.methods = []string{"sync.apply"}
	f.b.methods = []string{"sync.apply"}
	f.b.handle = func(context.Context, p.Object, *DataStream) (p.Object, error) {
		t.Error("unauthorized provider")
		return nil, auth
	}
	a, _ := f.connect()
	for i := range 24 {
		req := p.Object{"jsonrpc": "2.0", "id": fmt.Sprint(i), "method": "sync.apply", "params": p.Object{
			"request_id": uuid(time.Now()), "timeout_ms": 5000, "payload": p.Object{"root": "/allowed", "changes": []any{}, "bytes": 0, "stream": randomID(),
				"sha256": "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", "revision": "4f53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945"}}}
		r, err := a.Call(t.Context(), req, func(context.Context, *DataStream) error { t.Error("unauthorized upload"); return p.ErrStream })
		if err != nil {
			t.Fatal(i, err)
		}
		failure, _ := r["error"].(p.Object)
		if c, ok := p.ErrorCode(failure); !ok || c != "ERR_SCOPE_DENIED" {
			t.Fatal(i, c)
		}
	}
	t.Log("24 closed attachments preserved ERR_SCOPE_DENIED, zero executions")
}

func TestFreshHandshakeAfterRevoke(t *testing.T) {
	f := setup(t)
	f.pair()
	f.ga.route.Store(true)
	a, b := f.connect()
	if err := f.b.Revoke(b.peer.FP); err != nil {
		t.Fatal(err)
	}
	select {
	case <-a.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("revoked control still live")
	}
	for range 4 {
		rejected := f.accept()
		if s, e := f.a.Connect(t.Context(), "bench"); s != nil || e != auth {
			t.Fatal("fresh handshake", e)
		}
		if (<-rejected).err == nil {
			t.Fatal("accepted revoked pin")
		}
	}
}
