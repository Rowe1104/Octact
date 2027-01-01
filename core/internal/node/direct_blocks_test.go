package node

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestQUICUpgradeAndBlocks(t *testing.T) {
	if NativeOnly {
		t.Skip("legacy QUIC upgrade is excluded from octact_native")
	}
	a, _, _ := launch(t)
	b, _, _ := launch(t)
	if _, err := a.store.AddCode(b.store.Settings().Code(b.addr), "target"); err != nil {
		t.Fatal(err)
	}
	h, found := a.store.Find("target")
	if !found {
		t.Fatal("missing saved target")
	}
	if st, path, err := a.remoteStatus(t.Context(), h); err != nil || path != "lan" || st.TransportProtocol != "tcp" || st.NetworkScope != "unknown" {
		t.Fatalf("initial loopback status %s %+v %v", path, st.connectionInfo, err)
	}
	if _, err := b.store.AddCode(a.store.Settings().Code(a.addr), "caller"); err != nil {
		t.Fatal(err)
	}
	back, _ := b.store.Find("caller")
	reverse := b.getPeerClient(back)
	pc := a.getPeerClient(h)
	if !pc.blocks.Load() || pc.data[lan] == pc.pools[lan] {
		t.Fatal("feature or pool reservation missing")
	}
	loop := netip.MustParseAddr("127.0.0.1")
	pc.tryDirect(lan, loop, loop)
	for deadline := time.Now().Add(5 * time.Second); ; {
		if paths := pc.order(control, time.Now()); len(paths) > 0 && paths[0] == direct {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("QUIC did not become ready")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if st, path, err := a.remoteStatus(t.Context(), h); err != nil || path != "quic" || st.TransportProtocol != "quic" || st.NetworkScope != "unknown" {
		t.Fatalf("upgraded loopback status %s %+v %v", path, st.connectionInfo, err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; {
		if paths := reverse.order(control, time.Now()); len(paths) > 0 && paths[0] == direct {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("return path did not verify independently")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, path, err := b.remoteStatus(t.Context(), back); err != nil || path != "quic" {
		t.Fatalf("reverse status %s %v", path, err)
	}
	for _, client := range []*peerClient{pc, reverse} {
		client.mu.Lock()
		session := client.session
		client.mu.Unlock()
		if session == nil || addrIP(session.conn.LocalAddr()) != loop || addrIP(session.conn.RemoteAddr()) != loop {
			t.Fatal("bound LAN candidate lost loopback endpoints")
		}
	}
	root := t.TempDir()
	for _, download := range []bool{false, true} {
		raw := bytes.Repeat([]byte("传输与校验✨\n"), 100000)
		if download {
			rand.Read(raw)
		}
		src := filepath.Join(root, "来源")
		dst := filepath.Join(root, "结果")
		if err := os.WriteFile(src, raw, 0600); err != nil {
			t.Fatal(err)
		}
		from, to := "local", "target"
		if download {
			from, to = to, from
		}
		body, _ := json.Marshal(map[string]string{"from_host": from, "to_host": to, "from_path": src, "to_path": dst})
		value, _, err := a.handleFSTransfer(t.Context(), body)
		if err != nil {
			t.Fatal(err)
		}
		if v := value.(result); v["from_connection"] != "quic" && v["to_connection"] != "quic" {
			t.Fatalf("unexpected path %v", value)
		}
		got, err := os.ReadFile(dst)
		if err != nil || !bytes.Equal(raw, got) {
			t.Fatal("bad file", err)
		}
	}
	pc.mu.Lock()
	session := pc.session
	pc.mu.Unlock()
	session.conn.CloseWithError(0, "test fallback")
	if st, path, err := a.remoteStatus(t.Context(), h); err != nil || path != "lan" || st.TransportProtocol != "tcp" {
		t.Fatalf("fallback status %s %+v %v", path, st.connectionInfo, err)
	}
}

func TestBlockIntegrityAndConflict(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "before")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	raw := bytes.Repeat([]byte("test"), blockSize/4)
	buf, z := encodeBlock(raw)
	if !z {
		t.Fatal("text was not compressed")
	}
	if b, e := decodeBlock(bytes.NewReader(buf), z, blockHash(raw)); e != nil || !bytes.Equal(b, raw) {
		t.Fatal(e)
	}
	if _, e := decodeBlock(bytes.NewReader(buf), z, blockHash(nil)); e == nil {
		t.Fatal("digest mismatch accepted")
	}
	if _, e := decodeBlock(bytes.NewReader(append(buf, 0)), z, blockHash(raw)); e == nil {
		t.Fatal("trailing data accepted")
	}
	for _, state := range []string{"missing", "corrupt", "conflict", "cancel"} {
		p := filePlan{"file", int64(len(raw)), 0600, blockHash(raw), 0}
		b, err := createBlockFile(t.Context(), path, p)
		if err != nil {
			t.Fatal(err)
		}
		data := bytes.Clone(raw)
		if state == "corrupt" {
			data[0]++
		}
		if state != "missing" {
			if err = b.write(0, data); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		if state == "cancel" {
			cancel()
		}
		if state == "conflict" {
			if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if b.commit(ctx) == nil {
			t.Fatal(state)
		}
		cancel()
		if err = b.close(); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(path)
		if !bytes.Equal(got, []byte("old")) && !bytes.Equal(got, []byte("changed")) {
			t.Fatal("old file lost")
		}
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 {
		t.Fatal("residual stages")
	}
}

func TestNetworkCoalescing(t *testing.T) {
	ch := make(chan struct{}, 5)
	done := make(chan struct{}, 5)
	go coalesce(t.Context(), ch, 25*time.Millisecond, func() { done <- struct{}{} })
	for range 5 {
		ch <- struct{}{}
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("missed")
	}
	select {
	case <-done:
		t.Fatal("duplicate")
	case <-time.After(80 * time.Millisecond):
	}
}
