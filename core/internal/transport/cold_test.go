package transport

import (
	"context"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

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
