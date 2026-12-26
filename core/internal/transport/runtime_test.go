package transport

import (
	"net"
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
