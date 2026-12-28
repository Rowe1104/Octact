package node

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/localapi"
)

type fixture struct{}

func (fixture) Secure(dir string) error { return os.MkdirAll(dir, 0700) }
func (fixture) CheckFile(string) error  { return nil }
func (fixture) Lock(path string) (io.Closer, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
}
func (fixture) Replace(temp, target string) error                       { return os.Rename(temp, target) }
func (fixture) Desktop() string                                         { return "headless" }
func (fixture) Overview(string) (uint64, uint64, uint64, uint64, error) { return 1, 2, 3, 4, nil }

func launch(t *testing.T) (*Engine, localapi.Runtime, context.CancelFunc) {
	t.Helper()
	d := t.TempDir()
	fs := fixture{}
	store, err := config.Open(fs, d)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Update(func(c *config.Settings) { c.ListenAddr = "127.0.0.1:0" }); err != nil {
		t.Fatal(err)
	}
	store.Close()
	e := New(fs, d, "test")
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	if err = e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		deadline, done := context.WithTimeout(context.Background(), 2*time.Second)
		defer done()
		if err := e.Stop(deadline); err != nil {
			t.Error(err)
		}
	})
	client, err := localapi.Client(fs, d)
	if err != nil {
		t.Fatal(err)
	}
	return e, client, cancel
}

func TestInventoryRejectsWrongPinAndOldCredentials(t *testing.T) {
	a, api, _ := launch(t)
	b, other, cancel := launch(t)
	bad := api
	bad.Token = config.Secret()
	if _, err := bad.Call(t.Context(), "cli", "settings", json.RawMessage("{}")); err == nil {
		t.Fatal("wrong runtime token accepted")
	}
	h, err := config.Parse(b.store.Settings().Code(b.addr))
	if err != nil {
		t.Fatal(err)
	}
	fake := h
	fake.NodeID = config.NodeID([]byte("wrong"))
	if _, err = a.remote(t.Context(), fake); !errors.Is(err, errAuth) {
		t.Fatal("wrong certificate pin", err)
	}
	if got, err := a.remote(t.Context(), h); err != nil || got.NodeID != h.NodeID || got.Display {
		t.Fatal("status", err)
	}
	if _, err = other.Call(t.Context(), "ui", "reset_token", json.RawMessage("{}")); err != nil {
		t.Fatal(err)
	}
	if _, err = a.remote(t.Context(), h); !errors.Is(err, errAuth) {
		t.Fatal("old token", err)
	}
	cancel()
	select {
	case <-b.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("stop timeout")
	}
	if _, err = os.Stat(filepath.Join(b.dir, "runtime.json")); !os.IsNotExist(err) {
		t.Fatal("runtime record remains")
	}
	for _, addr := range []string{b.addr, other.Addr} {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			c.Close()
			t.Fatal("listener remains")
		}
	}
}
