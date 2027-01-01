//go:build !octact_native

package transport

import (
	"context"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	et "github.com/easytier/easytier/easytier-go"
	"github.com/easytier/easytier/easytier-go/proto/common"

	"octact/core/internal/config"
)

func TestRaceClosesLateSuccessfulSocket(t *testing.T) {
	winner, observer := net.Pipe()
	defer observer.Close()
	loser, peer := net.Pipe()
	defer peer.Close()
	c, err := raceTCP(t.Context(), func(ctx context.Context) (net.Conn, error) {
		<-ctx.Done()
		return loser, nil
	}, func(context.Context) (net.Conn, error) { return winner, nil })
	if err != nil || c != winner {
		t.Fatal(err)
	}
	defer c.Close()
	peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err = peer.Read(make([]byte, 1)); err != io.EOF {
		t.Fatal("late connection retained", err)
	}
}

func TestPrepareStatusSharesOpening(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewMeshSupervisor(t.Context(), "local", nil)
		defer s.Close()
		var opens atomic.Int32
		s.openFn = func(ctx context.Context, cfg MeshConfig) (*Mesh, error) {
			opens.Add(1)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(6 * time.Second):
				return &Mesh{opened: time.Now(), dialFn: func(context.Context, string, int) (net.Conn, error) {
					return nil, net.ErrClosed
				}}, nil
			}
		}
		s.StartClient(MeshConfig{Hostname: "test"})
		d := DefaultPeerDialer(s)
		h := config.Host{MeshIP: "10.79.67.2", MeshName: "group", MeshSecret: config.Secret()}
		short, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start := time.Now()
		if cold, err := d.PrepareMesh(short, h); cold || err == nil || time.Since(start) != time.Second {
			t.Fatal("short waiter did not detach")
		}
		if cold, err := d.PrepareMesh(t.Context(), h); !cold || err != nil || time.Since(start) != 6*time.Second {
			t.Fatal("lost in-flight open", err)
		}
		if _, err := d.MeshDial(t.Context(), h); err != net.ErrClosed || opens.Load() != 1 {
			t.Fatal("expected a real dial on the prepared mesh", err, opens.Load())
		}
	})
}

func TestAwaitTargetUsesExactRouteAndDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		list := func(context.Context) ([]*et.Route, error) {
			ip := uint32(0x0a010203)
			if time.Since(start) >= 6*time.Second {
				ip++
			}
			return []*et.Route{{Ipv4Addr: &common.Ipv4Inet{Address: &common.Ipv4Addr{Addr: ip}}}}, nil
		}
		if !awaitTarget(ctx, "10.1.2.4", list) || time.Since(start) != 6*time.Second {
			t.Fatal("did not wait for the requested target")
		}
		if awaitTarget(ctx, "10.1.2.5", list) || time.Since(start) != 10*time.Second {
			t.Fatal("missing target ignored deadline")
		}
	})
}

// A deliberately empty routing table and timed-out virtual TCP attempts.
// No WASM instance, relay or real socket is opened.
type statusMeshNode struct {
	*et.Instance
	queries, dials int
}

func (n *statusMeshNode) ListRoute(context.Context) ([]*et.Route, error) {
	n.queries++
	return nil, nil
}

func (n *statusMeshNode) Dial(ctx context.Context, _, _ string) (net.Conn, error) {
	n.dials++
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestPreparedStatusDialUsesOneRouteWaitAndOriginalDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewMeshSupervisor(t.Context(), "local", nil)
		defer s.Close()
		node := new(statusMeshNode)
		m := &Mesh{node: node, opened: time.Now()}
		s.openFn = func(context.Context, MeshConfig) (*Mesh, error) { return m, nil }
		s.StartClient(MeshConfig{Hostname: "test"})
		h := config.Host{MeshIP: "10.79.67.1", MeshName: "group", MeshSecret: config.Secret()}
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 13*time.Second)
		defer cancel()
		if cold, err := s.prepareStatus(ctx, h); !cold || err != nil || time.Since(start) != routeWait {
			t.Fatal("unbounded route observation", cold, err, time.Since(start))
		}
		queries := node.queries
		// net/http detaches the request deadline when creating its dial context.
		dial := context.WithoutCancel(WithPreparedStatus(ctx))
		if _, err := s.DialMesh(dial, h); err == nil || time.Since(start) != 13*time.Second || node.queries != queries || node.dials < 4 {
			t.Fatal("wrong dial budget or repeated route wait", err, time.Since(start), node.queries, node.dials)
		}
		short, stop := context.WithTimeout(t.Context(), 4*time.Second)
		defer stop()
		if _, err := s.prepareStatus(short, h); err != nil || node.queries != queries {
			t.Fatal("short deadline spent on route observation", err)
		}
		m.opened = time.Now().Add(-time.Minute)
		if cold, err := s.prepareStatus(t.Context(), h); cold || err != nil {
			t.Fatal("mature mesh marked cold", cold, err)
		}
		start = time.Now()
		if _, err := m.Dial(t.Context(), h.MeshIP, VirtualPort); err == nil || time.Since(start) != meshDialTimeout {
			t.Fatal("standard dial budget changed", err, time.Since(start))
		}
	})
}

func TestPrimeAndColdFailuresKeepOneInstance(t *testing.T) {
	s := NewMeshSupervisor(t.Context(), "local", nil)
	defer s.Close()
	var opens, dials atomic.Int32
	s.openFn = func(context.Context, MeshConfig) (*Mesh, error) {
		opens.Add(1)
		return &Mesh{opened: time.Now(), dialFn: func(context.Context, string, int) (net.Conn, error) { dials.Add(1); return nil, net.ErrClosed }}, nil
	}
	s.StartClient(MeshConfig{Hostname: "test"})
	h := config.Host{MeshIP: "10.79.67.2", MeshName: "group", MeshSecret: config.Secret()}
	s.Prime(t.Context(), h)
	for range 3 {
		_, _ = s.DialMesh(t.Context(), h)
	}
	if opens.Load() != 1 || dials.Load() != 3 {
		t.Fatalf("opened=%d dials=%d", opens.Load(), dials.Load())
	}
}
