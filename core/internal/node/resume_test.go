package node

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestResumeAfterLostPartAndCommitReceipts(t *testing.T) {
	a, _, _ := launch(t)
	b, _, _ := launch(t)
	var first, second, queries, commits atomic.Int32
	closeResponse := func(w http.ResponseWriter) {
		c, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		c.Close()
	}
	proxy := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case blockPath + "part":
			switch r.URL.Query().Get("i") {
			case "0":
				if first.Add(1) == 1 {
					b.handlePeer(httptest.NewRecorder(), r)
					closeResponse(w)
					return
				}
			case "1":
				if second.Add(1) == 1 {
					closeResponse(w)
					return
				}
			}
		case blockPath + "status":
			queries.Add(1)
		case blockPath + "commit":
			commits.Add(1)
			b.handlePeer(httptest.NewRecorder(), r)
			closeResponse(w)
			return
		}
		b.handlePeer(w, r)
	}))
	proxy.TLS = &tls.Config{Certificates: []tls.Certificate{b.store.Certificate()}, MinVersion: tls.VersionTLS13}
	proxy.StartTLS()
	defer proxy.Close()
	_, err := a.store.AddCode(b.store.Settings().Code(proxy.Listener.Addr().String()), "peer")
	if err != nil {
		t.Fatal(err)
	}
	h, _ := a.store.Find("peer")
	if _, _, err := a.remoteStatus(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
	raw := make([]byte, 4*blockSize)
	rand.Read(raw)
	if err := os.WriteFile(src, raw, 0600); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]string{"from_path": src, "to_path": dst, "to_host": "peer"})
	if _, _, err := a.handleFSTransfer(t.Context(), data); err != nil {
		t.Fatal(err)
	}
	if first.Load() != 1 || second.Load() != 2 || queries.Load() < 3 || commits.Load() != 1 {
		t.Fatalf("first=%d second=%d query=%d commit=%d", first.Load(), second.Load(), queries.Load(), commits.Load())
	}
	got, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatal(err)
	}
	if m, _ := filepath.Glob(filepath.Join(root, ".octact-*")); len(m) > 0 {
		t.Fatal("staging leak")
	}
}

func TestAbandonedBlockSessionReaped(t *testing.T) {
	a, _, _ := launch(t)
	b, _, _ := launch(t)
	h, err := a.store.AddCode(b.store.Settings().Code(b.addr), "peer")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dest := filepath.Join(root, "dest")
	if err := os.WriteFile(dest, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	q, _ := json.Marshal(openBlocks{Path: dest, Plan: filePlan{Name: "dest", Size: blockSize, SHA: blockHash(make([]byte, blockSize))}})
	client := blockClient{e: a, h: h, flow: upload}
	res, _, err := client.request(t.Context(), "POST", "open", q, "", false)
	if err != nil {
		t.Fatal(err)
	}
	var st blockState
	err = json.NewDecoder(res.Body).Decode(&st)
	res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	b.blocks.mu.Lock()
	s := b.blocks.items[st.ID]
	b.blocks.mu.Unlock()
	s.mu.Lock()
	s.expires = time.Time{}
	s.mu.Unlock()
	b.expireBlocks(false)
	old, err := os.ReadFile(dest)
	if err != nil || string(old) != "old" {
		t.Fatal("destination modified")
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 {
		t.Fatal("abandoned temporary file")
	}
}
