//go:build linux || darwin

package uds

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"octact/core/ports"
)

const id = "0123456789abcdef0123456789abcdef"

func privateDir(t *testing.T) string {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(home, ".ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	return root
}
func self(int) (uint32, int, error) { return uint32(os.Geteuid()), os.Getpid(), nil }
func TestEndpointOwnership(t *testing.T) {
	root := privateDir(t)
	local := New(root, self)
	if _, err := local.Listen(id, "api"); err == nil {
		t.Fatal("unlocked")
	}
	lock, won, err := local.AcquireLock(id)
	if err != nil || !won {
		t.Fatal(err)
	}
	if _, won, err := New(root, self).AcquireLock(id); err != nil || won {
		t.Fatal("second owner", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for _, ep := range []string{"api", "admin", "stop"} {
		endpoint := ports.IPCEndpoint(ep)
		l, err := local.Listen(id, endpoint)
		if err != nil {
			t.Fatal(err)
		}
		if !errors.Is(lock.Release(), syscall.EBUSY) {
			t.Fatal("lost lock")
		}
		if _, err := checkedSocket(l.Address()); err != nil {
			t.Fatal(err)
		}
		c, err := local.Dial(ctx, id, endpoint)
		if err != nil {
			t.Fatal(err)
		}
		s, err := l.Accept(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !c.Peer().Verified || !s.Peer().Verified {
			t.Fatal("missing credentials")
		}
		c.Close()
		s.Close()
		if _, err := local.Listen(id, endpoint); !errors.Is(err, syscall.EADDRINUSE) {
			t.Fatal("live socket removed", err)
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(root, id, "api.sock")
	fd, err := socket()
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Bind(fd, &syscall.SockaddrUnix{Name: path}); err != nil {
		t.Fatal(err)
	}
	syscall.Close(fd)
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	l, err := local.Listen(id, "api")
	if err != nil {
		t.Fatal(err)
	}
	foreign := New(root, func(int) (uint32, int, error) { return uint32(os.Geteuid() + 1), 0, nil })
	if _, err := foreign.Dial(ctx, id, "api"); !errors.Is(err, os.ErrPermission) {
		t.Fatal("foreign uid")
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("owner.lock", path); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Listen(id, "api"); err == nil {
		t.Fatal("followed link")
	}
	if _, err := os.Readlink(path); err != nil {
		t.Fatal("deleted link")
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0777); err != nil {
		t.Fatal(err)
	}
	if _, _, err := local.AcquireLock(id); err == nil {
		t.Fatal("wide root")
	}
}
