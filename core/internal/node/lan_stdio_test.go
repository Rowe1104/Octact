package node

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"octact/core/internal/config"
)

func TestLANStdioBackends(t *testing.T) {
	for _, running := range []bool{false, true} {
		a, _, _ := launch(t)
		b, _, _ := launch(t)
		ac, bc := a.store.Settings(), b.store.Settings()
		h := new(statusHost)
		dir := t.TempDir()
		store, err := config.Open(h, dir)
		if err != nil {
			t.Fatal(err)
		}
		if err = store.Update(func(c *config.Settings) { c.EasyTierEnabled = true }); err != nil {
			t.Fatal(err)
		}
		for alias, code := range map[string]string{"甲 🐙": ac.Code(a.addr), "乙": bc.Code(b.addr)} {
			if _, err = store.AddCode(code, alias); err != nil {
				t.Fatal(err)
			}
		}
		if err = store.Close(); err != nil {
			t.Fatal(err)
		}
		if running {
			node := New(h, dir, "test")
			if err = node.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			defer node.Stop(t.Context())
		}
		e := New(h, dir, "test")
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		in, w := io.Pipe()
		out, r := io.Pipe()
		done := make(chan error, 1)
		go func() {
			defer r.Close()
			done <- e.ServeMCP(ctx, in, r)
		}()
		scan := bufio.NewScanner(out)
		read := func() string {
			t.Helper()
			if !scan.Scan() || !json.Valid(scan.Bytes()) {
				t.Fatal("missing or malformed JSON-RPC frame")
			}
			for _, secret := range []string{ac.Token, bc.Token, ac.MeshSecret, bc.MeshSecret} {
				if strings.Contains(scan.Text(), secret) {
					t.Fatal("credential in response")
				}
			}
			return scan.Text()
		}
		if _, err = io.WriteString(w, initialize+"\n"+initialized+"\n"); err != nil {
			t.Fatal(err)
		}
		read()
		for round := range 2 {
			revoked := round == 1
			base := round*2 + 2
			want := ac.NodeID
			if revoked {
				if err := a.resetToken(); err != nil {
					t.Fatal(err)
				}
				want = "ERR_AUTH"
			}
			// Pipeline both targets. A revoked token must affect only its own ID.
			for id, alias := range []string{"甲 🐙", "乙"} {
				params := result{"name": "host_status", "arguments": result{"host": alias}}
				request := result{"jsonrpc": "2.0", "id": id + base, "method": "tools/call", "params": params}
				if err := json.NewEncoder(w).Encode(request); err != nil {
					t.Fatal(err)
				}
			}
			replies := map[int]string{}
			for range 2 {
				line := read()
				var msg struct{ ID int }
				if json.Unmarshal([]byte(line), &msg) != nil {
					t.Fatal("unexpected stdout")
				}
				replies[msg.ID-base] = line
			}
			if !strings.Contains(replies[0], want) || strings.Contains(replies[0], bc.NodeID) || !strings.Contains(replies[1], bc.NodeID) || strings.Contains(replies[1], ac.NodeID) {
				t.Fatalf("wrong target, running=%t revoked=%t", running, revoked)
			}
		}
		w.Close()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if (e.store == nil) != running || h.dials.Load() < 2 || h.public.Load() != 0 || e.mesh != nil || e.direct != nil || e.api != nil {
			t.Fatal("wrong backend or unexpected network capability")
		}
		if !running {
			if _, err := os.Lstat(filepath.Join(dir, "runtime.json")); !os.IsNotExist(err) || h.listeners.Load() != 0 || e.dialer.MeshDial != nil || e.dialer.PrepareMesh != nil {
				t.Fatal("standalone listener or mesh")
			}
			for _, host := range e.store.Hosts() {
				pc := e.newPeerClient(host)
				if pc.pools[lan] == nil || pc.pools[mesh] != nil || pc.pools[direct] != nil {
					t.Fatal("unexpected transport")
				}
				pc.closeIdle()
			}
		}
	}
}

func TestLANStdioNoSource(t *testing.T) {
	h := new(statusHost)
	dir := t.TempDir()
	store, err := config.Open(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Update(func(c *config.Settings) { c.ListenAddr = "0.0.0.0:7680" }); err != nil {
		t.Fatal(err)
	}
	store.Close()
	e := New(h, dir, "test")
	var out strings.Builder
	if err := e.ServeMCP(t.Context(), io.NopCloser(strings.NewReader(initialize+"\n")), &out); err != config.ErrInvalid || out.Len() != 0 || e.dialer != nil || h.listeners.Load() != 0 || h.public.Load() != 0 {
		t.Fatal("invalid local source accepted", err)
	}
}
