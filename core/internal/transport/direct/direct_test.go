package direct

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

type files struct{}

func (files) Secure(path string) error { return os.MkdirAll(path, 0700) }
func (files) CheckFile(string) error   { return nil }
func (files) Lock(path string) (io.Closer, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
}
func (files) Replace(tmp, path string) error { return os.Rename(tmp, path) }

func identity(t testing.TB, name string) *config.Store {
	t.Helper()
	store, err := config.Open(files{}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Update(func(c *config.Settings) {
		c.Name = name
		c.EasyTierEnabled = false
		c.RelayPeers = nil
	}); err != nil {
		t.Fatal(err)
	}
	return store
}

func snapshot(store *config.Store) protocol.PeerStatus {
	s := store.Settings()
	return protocol.PeerStatus{
		NodeID: s.NodeID, Name: s.Name, Hostname: "测试机", OS: runtime.GOOS,
		Arch: runtime.GOARCH, CPUs: runtime.NumCPU(), Version: "v2-test",
	}
}

var loop4 = netip.MustParseAddr("127.0.0.1")

func serve(t testing.TB, network string, ip netip.Addr, local, caller *config.Store, src Source) (*Server, Target) {
	t.Helper()
	if src == nil {
		src = func(context.Context) (protocol.PeerStatus, error) { return snapshot(local), nil }
	}
	s, err := Listen(network, netip.AddrPortFrom(ip, 0), local, caller.Settings().NodeID, src)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s listener %s", network, s.Addr())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	c := local.Settings()
	target := Target{NodeID: c.NodeID, Token: c.Token}
	if network == "tcp" {
		target.TCP = s.Addr()
	} else {
		target.QUIC = s.Addr()
	}
	return s, target
}

func TestColdStatus(t *testing.T) {
	a, b := identity(t, "调用端 ✨"), identity(t, "状态机 雪❄")
	for _, ip := range []netip.Addr{loop4, netip.IPv6Loopback()} {
		for _, network := range []string{"tcp", "quic"} {
			t.Run(network+family(ip), func(t *testing.T) {
				s, forward := serve(t, network, ip, b, a, nil)
				r, reverse := serve(t, network, ip, a, b, nil)
				check := func(from, to *config.Store, target Target, addr netip.AddrPort) {
					got, err := Probe(t.Context(), from, target)
					if err != nil || got.Status != snapshot(to) || got.Transport != network || got.Remote != addr {
						t.Errorf("unexpected %s status, address or transport: %v", network, err)
					}
				}
				var wg sync.WaitGroup
				for range 4 {
					wg.Go(func() { check(a, b, forward, s.Addr()) })
					wg.Go(func() { check(b, a, reverse, r.Addr()) })
				}
				wg.Wait()
			})
		}
	}
}

// A live listener with no accept loop catches even an attempted TCP fallback
// that fails during TLS or authorization, before status collection.
func unusedTCP(t *testing.T) netip.AddrPort {
	t.Helper()
	l, err := net.ListenTCP("tcp4", net.TCPAddrFromAddrPort(netip.AddrPortFrom(loop4, 0)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer l.Close()
		if err := l.SetDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		conn, err := l.AcceptTCP()
		if err == nil {
			conn.Close()
			t.Fatal("unexpected TCP fallback")
		}
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatal(err)
		}
	})
	return l.Addr().(*net.TCPAddr).AddrPort()
}

func TestRejectIdentityAndCredentials(t *testing.T) {
	a, b := identity(t, "主控"), identity(t, "节点")
	for _, network := range []string{"tcp", "quic"} {
		t.Run(network, func(t *testing.T) {
			var calls atomic.Int32
			_, target := serve(t, network, loop4, b, a, func(context.Context) (protocol.PeerStatus, error) {
				calls.Add(1)
				return snapshot(a), nil // valid TLS peer, wrong status body
			})
			if network == "quic" {
				target.TCP = unusedTCP(t)
			}
			reject := func(bad Target, count int32) {
				t.Helper()
				got, err := Probe(t.Context(), a, bad)
				if !errors.Is(err, protocol.ErrAuth) || got != (Result{}) || calls.Load() != count {
					t.Fatalf("auth failure not terminal: %v, status calls %d", err, calls.Load())
				}
			}
			bad := target
			bad.NodeID = a.Settings().NodeID
			reject(bad, 0)
			bad = target
			bad.Token = config.Secret()
			reject(bad, 0)
			reject(target, 1)
			if err := b.Update(func(c *config.Settings) { c.Token = config.Secret() }); err != nil {
				t.Fatal(err)
			}
			reject(target, 1)
		})
	}
}

func TestRejectUnpairedCaller(t *testing.T) {
	a, b, other := identity(t, "主控"), identity(t, "服务"), identity(t, "未配对")
	for _, network := range []string{"tcp", "quic"} {
		_, target := serve(t, network, loop4, b, a, func(context.Context) (protocol.PeerStatus, error) {
			t.Error("read status of unpaired caller")
			return snapshot(b), nil
		})
		// Even knowing the right bearer is insufficient without the client certificate.
		if _, err := Probe(t.Context(), other, target); err == nil {
			t.Fatal(network, "accepted wrong caller")
		}
	}
}

// Discard QUIC packets deterministically, without relying on ICMP behavior.
func udpSink(t *testing.T) (netip.AddrPort, func()) {
	t.Helper()
	sink, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(loop4, 0)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sink.Close() })
	addr := sink.LocalAddr().(*net.UDPAddr).AddrPort()
	return addr, func() {
		t.Helper()
		if err := sink.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		_, from, err := sink.ReadFromUDPAddrPort(make([]byte, 2048))
		if err != nil || from.Addr() != loop4 {
			t.Fatal("no QUIC attempt", err)
		}
		t.Logf("discarded UDP %s -> %s", from, addr)
	}
}

func TestCancelDuringDial(t *testing.T) {
	a, b := identity(t, "主控"), identity(t, "服务")
	dst, wait := udpSink(t)
	target := Target{NodeID: b.Settings().NodeID, Token: b.Settings().Token, QUIC: dst, TCP: unusedTCP(t)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := Probe(ctx, a, target)
		done <- err
	}()
	wait()
	cancel()
	if err := await(t, done); !errors.Is(err, context.Canceled) {
		t.Fatal("cancel during QUIC dial", err)
	}
}

func TestUDPUnavailable(t *testing.T) {
	a, b := identity(t, "主控"), identity(t, "服务")
	tcp, target := serve(t, "tcp", loop4, b, a, nil)
	dst, wait := udpSink(t)
	target.QUIC = dst
	ctx, cancel := context.WithTimeout(t.Context(), 800*time.Millisecond)
	defer cancel()
	got, err := Probe(ctx, a, target)
	if err != nil || got.Transport != "tcp" || got.Remote != tcp.Addr() || got.Status != snapshot(b) {
		t.Fatal("missing authenticated TCP fallback", err)
	}
	wait()
	target.TCP = netip.AddrPort{}
	short, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	if _, err := Probe(short, a, target); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("UDP-only deadline", err)
	}
}

func TestExplicitEndpointsOnly(t *testing.T) {
	a, b := identity(t, "主控"), identity(t, "服务")
	// A nil underlying socket panics if a rejected address reaches WriteTo.
	p := packets{ip: loop4, peer: netip.AddrPortFrom(loop4, 10001)}
	for _, text := range []string{"0.0.0.0:7", "[::]:7", "192.0.2.1:7", "[2001:db8::1]:7", "[::ffff:127.0.0.1]:7", "[::1%zone]:7"} {
		addr := netip.MustParseAddrPort(text)
		if _, err := p.WriteTo(nil, net.UDPAddrFromAddrPort(addr)); !errors.Is(err, protocol.ErrParams) {
			t.Fatal("packet guard", err)
		}
		for _, network := range []string{"tcp", "quic"} {
			if _, err := Listen(network, addr, b, a.Settings().NodeID, func(context.Context) (protocol.PeerStatus, error) { return snapshot(b), nil }); !errors.Is(err, protocol.ErrParams) {
				t.Fatal("invalid bind permitted", err)
			}
			target := Target{NodeID: b.Settings().NodeID, Token: b.Settings().Token}
			if network == "tcp" {
				target.TCP = addr
			} else {
				target.QUIC = addr
			}
			if _, err := Probe(t.Context(), a, target); !errors.Is(err, protocol.ErrParams) {
				t.Fatal("invalid endpoint permitted", err)
			}
		}
	}
	if _, err := p.WriteTo(nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(loop4, 10002))); !errors.Is(err, protocol.ErrParams) {
		t.Fatal("unexpected destination port", err)
	}
}
