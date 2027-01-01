//go:build !octact_native

package transport

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	et "github.com/easytier/easytier/easytier-go"
	"github.com/easytier/easytier/easytier-go/proto/common"

	"octact/core/internal/config"
)

func TestNamedStatusRelayJoin(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		age, deadline, directAt, want time.Duration
		cancel, disappear             bool
	}{
		{"relay", 0, routeWait, routeWait, relayJoinWindow, false, false},
		{"direct", 0, routeWait, 0, 0, false, false},
		{"promoted", 0, routeWait, routePoll, routePoll, false, false},
		{"primed", relayJoinWindow, routeWait, routeWait, 0, false, false},
		{"short", 0, routePoll / 2, routeWait, 0, false, false},
		{"cancel", 0, routeWait, routeWait, routePoll / 2, true, false},
		{"vanished", 0, routeWait, routeWait, relayJoinWindow, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				ctx, cancel := context.WithTimeout(t.Context(), tc.deadline)
				defer cancel()
				if tc.cancel {
					time.AfterFunc(routePoll/2, cancel)
				}
				calls := 0
				list := func(context.Context) ([]*et.Route, error) {
					calls++
					elapsed := time.Since(start)
					if calls > 1 && tc.disappear {
						return nil, nil
					}
					cost := int32(2)
					if elapsed >= tc.directAt {
						cost = 1
					}
					return []*et.Route{joinRoute(0x0a000002, 1), joinRoute(0x0a000001, cost)}, nil
				}
				if !observeTarget(ctx, "10.0.0.1", list, start.Add(-tc.age)) || time.Since(start) != tc.want || calls > 5 {
					t.Fatal(time.Since(start), calls)
				}
				calls = 0
				if !tc.cancel && (!awaitTarget(ctx, "10.0.0.1", list) || time.Since(start) != tc.want) {
					t.Fatal("ordinary dial delayed")
				}
			})
		})
	}
}

type joinMesh struct {
	*statusMeshNode
}

func (*joinMesh) ListRoute(context.Context) ([]*et.Route, error) {
	return []*et.Route{joinRoute(0x0a000001, 2), joinRoute(0x0a000002, 1)}, nil
}

func joinRoute(ip uint32, cost int32) *et.Route {
	return &et.Route{Cost: cost, Ipv4Addr: &common.Ipv4Inet{Address: &common.Ipv4Addr{Addr: ip}}}
}

// Both peers share one freshly primed instance. A relay observation cannot
// serialize a direct probe behind it or invalidate the instance on cancel.
func TestJoinWindowSharesMeshWithoutBlockingDirectPeer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewMeshSupervisor(t.Context(), "local", nil)
		defer s.Close()
		var opens int
		s.openFn = func(context.Context, MeshConfig) (*Mesh, error) {
			opens++
			return &Mesh{opened: time.Now(), node: &joinMesh{new(statusMeshNode)}}, nil
		}
		s.StartClient(MeshConfig{Hostname: "test"})
		h := config.Host{MeshName: "group", MeshSecret: config.Secret(), MeshIP: "10.0.0.1"}
		s.Prime(t.Context(), h)
		direct := h
		direct.MeshIP = "10.0.0.2"
		start := time.Now()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan struct{})
		go func() { defer close(done); s.prepareStatus(ctx, h) }()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("relay did not wait")
		default:
		}
		if cold, err := s.prepareStatus(t.Context(), direct); !cold || err != nil || time.Since(start) != 0 {
			t.Fatal("direct peer blocked", err)
		}
		cancel()
		<-done
		if time.Since(start) != 0 {
			t.Fatal("late cancellation")
		}
		time.Sleep(relayJoinWindow)
		if cold, err := s.prepareStatus(t.Context(), h); !cold || err != nil || time.Since(start) != relayJoinWindow || opens != 1 {
			t.Fatal("reopened or repeated wait", opens, err)
		}
	})
}
