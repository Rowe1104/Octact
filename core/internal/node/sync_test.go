package node

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

func syncPair(t *testing.T) (*Engine, *Engine, config.Host) {
	t.Helper()
	a, _, _ := launch(t)
	b, _, _ := launch(t)
	h, err := a.store.AddCode(b.store.Settings().Code(b.addr), "target")
	if err != nil {
		t.Fatal(err)
	}
	h, _ = a.store.Find(h.NodeID)
	if _, _, err = a.remoteStatus(t.Context(), h); err != nil || !a.getPeerClient(h).delta.Load() {
		t.Fatalf("sync missing %v", err)
	}
	return a, b, h
}
func moveTest(ctx context.Context, a *Engine, src, dst string, down bool) (result, error) {
	from, to := "local", "target"
	if down {
		from, to = to, from
	}
	data, _ := json.Marshal(map[string]string{"from_path": src, "to_path": dst, "from_host": from, "to_host": to})
	v, _, err := a.handleFSTransfer(ctx, data)
	if err != nil {
		return nil, err
	}
	return v.(result), nil
}
func saveTest(t *testing.T, path string, p []byte) {
	t.Helper()
	if err := os.WriteFile(path, p, 0600); err != nil {
		t.Fatal(err)
	}
}
func checkTest(t *testing.T, path string, p []byte) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(b, p) {
		t.Fatalf("unexpected content at %s: %v", path, err)
	}
}
func TestSyncIncrementalIndependentAndConflict(t *testing.T) {
	a, _, _ := syncPair(t)
	for _, down := range []bool{false, true} {
		dir := t.TempDir()
		src := filepath.Join(dir, "中文 & #1")
		dst := filepath.Join(dir, "合并 ✨")
		if os.MkdirAll(filepath.Join(src, "nested", "empty"), 0700) != nil || os.Mkdir(dst, 0700) != nil {
			t.Fatal("mkdir")
		}
		data := make([]byte, 3*pieceSize)
		rand.Read(data)
		x, y := "one.txt", "nested/two.txt"
		saveTest(t, filepath.Join(src, x), data)
		saveTest(t, filepath.Join(src, y), data)
		saveTest(t, filepath.Join(dst, "keep"), []byte("unrelated"))
		saveTest(t, filepath.Join(src, "zero"), nil)
		run := func(want int64) {
			t.Helper()
			r, err := moveTest(t.Context(), a, src, dst, down)
			if err != nil || r["transfer_protocol"] != "sync-1" || r["transferred_bytes"] != want || r["reused_bytes"] != int64(2*len(data))-want {
				t.Fatalf("stats %v %v", r, err)
			}
		}
		run(int64(len(data)))
		run(0)
		fi, _ := os.Stat(filepath.Join(dst, x))
		fj, _ := os.Stat(filepath.Join(dst, y))
		if os.SameFile(fi, fj) {
			t.Fatal("duplicates must be independent")
		}
		if st, err := os.Stat(filepath.Join(dst, "nested", "empty")); err != nil || !st.IsDir() {
			t.Fatal("empty dir")
		}
		changed := bytes.Clone(data)
		changed[2] ^= 1
		saveTest(t, filepath.Join(src, y), changed)
		run(pieceSize)
		checkTest(t, filepath.Join(dst, x), data)
		checkTest(t, filepath.Join(dst, y), changed)
		checkTest(t, filepath.Join(dst, "keep"), []byte("unrelated"))
		if err := os.Chmod(filepath.Join(dst, y), 0400); err != nil {
			t.Fatal(err)
		}
		saveTest(t, filepath.Join(src, x), changed)
		saveTest(t, filepath.Join(src, y), data)
		if _, err := moveTest(t.Context(), a, src, dst, down); err == nil {
			t.Fatal("accepted read-only target")
		}
		checkTest(t, filepath.Join(dst, x), data)
		checkTest(t, filepath.Join(dst, y), changed)
		os.Chmod(filepath.Join(dst, y), 0600)
	}
}
func TestSyncPersistenceRestartAndTampering(t *testing.T) {
	a, b, h := syncPair(t)
	root := t.TempDir()
	src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
	data := make([]byte, 8*pieceSize)
	rand.Read(data)
	saveTest(t, src, data)
	plan, err := scanSource(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.root.Close()
	peer := "remote:" + a.store.Settings().NodeID
	scope := blockHash([]byte(src))
	s, err := b.receiver(t.Context(), plan, peer, scope, dst)
	if err != nil {
		t.Fatal(err)
	}
	if s.accept(0, data[1:pieceSize+1]) == nil {
		t.Fatal("bad part accepted")
	}
	for i := 0; i < 3; i++ {
		if err := s.accept(i, data[i*pieceSize:(i+1)*pieceSize]); err != nil {
			t.Fatal(err)
		}
	}
	if s.publish(t.Context()) == nil {
		t.Fatal("published missing chunks")
	}
	if err = s.cache.release(false); err != nil {
		t.Fatal(err)
	}
	saveTest(t, filepath.Join(s.cache.path, plan.pieces[1].hash), []byte("corrupt"))
	for _, id := range []struct{ peer, src, dst string }{{peer + "x", scope, dst}, {peer, scope + "x", dst}, {peer, scope, dst + "x"}} {
		other, e := b.receiver(t.Context(), plan, id.peer, id.src, id.dst)
		if e != nil || other.resumed != 0 {
			t.Fatalf("cross identity %v", e)
		}
		other.cache.release(true)
	}
	// Stop both processes' engines and reconstruct entirely new stores/clients.
	for _, old := range []*Engine{a, b} {
		if err = old.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	start := func(dir string) *Engine {
		n := New(fixture{}, dir, "restart")
		if err := n.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = n.Stop(context.Background()) })
		return n
	}
	a = start(a.dir)
	b = start(b.dir)
	if b.store.Settings().NodeID != h.NodeID {
		t.Fatal("identity lost")
	}
	if _, err = a.store.AddCode(b.store.Settings().Code(b.addr), "target"); err != nil {
		t.Fatal(err)
	}
	r, err := moveTest(t.Context(), a, src, dst, false)
	if err != nil || r["resumed_bytes"] != int64(2*pieceSize) || r["transferred_bytes"] != int64(6*pieceSize) {
		t.Fatalf("%v %v", r, err)
	}
	checkTest(t, dst, data)
	if _, err = os.Stat(s.cache.path); !os.IsNotExist(err) {
		t.Fatal("cache leak")
	}
}
func TestSyncBoundariesAndExpiry(t *testing.T) {
	a, _, _ := syncPair(t)
	for _, bad := range []string{"../escape", "/abs", "a\\b", "a/../b", "C:stream", ".", "a//b", "a/."} {
		if cleanEntry(bad) {
			t.Fatal(bad)
		}
	}
	if _, err := compilePlan(manifest{Tree: true, Entries: []syncEntry{{Name: "a", Dir: true}, {Name: "A", Dir: true}}}); err == nil {
		t.Fatal("collision")
	}
	root := t.TempDir()
	src := filepath.Join(root, "source")
	dst := filepath.Join(root, "dest")
	data := make([]byte, 4*pieceSize)
	rand.Read(data)
	saveTest(t, src, data)
	p, err := scanSource(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	defer p.root.Close()
	s, err := a.receiver(t.Context(), p, "peer", src, dst)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.accept(0, data[:pieceSize]); err != nil {
		t.Fatal(err)
	}
	s.cache.release(false)
	data[22] ^= 1
	saveTest(t, src, data)
	if _, err = p.read(0); err == nil {
		t.Fatal("source changed")
	}
	p2, err := scanSource(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	defer p2.root.Close()
	s2, err := a.receiver(t.Context(), p2, "peer", src, dst)
	if err != nil || s2.resumed != 0 {
		t.Fatalf("stale source %v", err)
	}
	s2.cache.release(true)
	past := time.Now().Add(-cacheTTL - time.Minute)
	if err = os.Chtimes(s.cache.path, past, past); err != nil {
		t.Fatal(err)
	}
	if _, err = a.claim(t.Context(), "", 0); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(s.cache.path); !os.IsNotExist(err) {
		t.Fatal("not expired")
	}
	c, err := a.claim(t.Context(), blockHash([]byte("a")), maxSyncBytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.claim(t.Context(), blockHash([]byte("b")), 1); err == nil {
		t.Fatal("quota")
	}
	c.release(true)
	if os.Symlink(src, dst) == nil {
		if _, err := scanSource(t.Context(), dst); err == nil {
			t.Fatal("source link")
		}
		if _, err := a.receiver(t.Context(), p, "peer", src, dst); err == nil {
			t.Fatal("dest link")
		}
	}
}
func TestSyncLostAckAndSingleCommit(t *testing.T) {
	a, _, _ := launch(t)
	b, _, _ := launch(t)
	var seen, commits atomic.Int32
	proxy := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == blockPath+"part" && r.URL.Query().Get("i") == "0" && seen.Add(1) == 1 || r.URL.Path == blockPath+"commit" && commits.Add(1) == 1 {
			b.handlePeer(httptest.NewRecorder(), r)
			c, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				c.Close()
			}
			return
		}
		b.handlePeer(w, r)
	}))
	proxy.TLS = &tls.Config{Certificates: []tls.Certificate{b.store.Certificate()}, ClientAuth: tls.RequestClientCert, MinVersion: tls.VersionTLS13}
	proxy.StartTLS()
	defer proxy.Close()
	if _, err := a.store.AddCode(b.store.Settings().Code(proxy.Listener.Addr().String()), "target"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	data := make([]byte, 5*pieceSize)
	rand.Read(data)
	saveTest(t, filepath.Join(root, "src"), data)
	r, err := moveTest(t.Context(), a, filepath.Join(root, "src"), filepath.Join(root, "dst"), false)
	if err != nil || r["transfer_protocol"] != "sync-1" || seen.Load() != 1 || commits.Load() != 1 {
		t.Fatalf("commit replay: %v %v %d %d", err, r, seen.Load(), commits.Load())
	}
}
func TestSyncExplicitCancelAndConcurrentControl(t *testing.T) {
	a, b, h := syncPair(t)
	pc := a.getPeerClient(h)
	pc.budget.mu.Lock()
	for i := range pc.budget.paths {
		d := pc.budget.paths[i].direction(upload, time.Now())
		d.rate = minRate
		d.window = 1
	}
	pc.budget.mu.Unlock()
	root := t.TempDir()
	data := make([]byte, 10*pieceSize)
	rand.Read(data)
	src := filepath.Join(root, "src")
	saveTest(t, src, data)
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Go(func() {
			_, err := moveTest(ctx, a, src, filepath.Join(root, fmt.Sprint(i)), false)
			if !errors.Is(err, protocol.ErrCancelled) {
				t.Errorf("cancel=%v", err)
			}
		})
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		pc.budget.mu.Lock()
		n := len(pc.budget.queue)
		pc.budget.mu.Unlock()
		if n >= 7 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no queued requests")
		}
		time.Sleep(time.Millisecond)
	}
	start := time.Now()
	if _, _, err := a.remoteStatus(t.Context(), h); err != nil || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("control blocked: %v", err)
	}
	cancel(protocol.ErrCancelled)
	wg.Wait()
	entries, _ := os.ReadDir(filepath.Join(b.dir, cacheDir))
	for _, f := range entries {
		if f.IsDir() {
			t.Fatalf("cancel retained %v", f.Name())
		}
	}
}
func TestSyncBudgetAndCompression(t *testing.T) {
	var b flowBudget
	b.control(lan, 20*time.Millisecond, false)
	g := b.paths[lan].direction(upload, time.Now())
	base := g.rate
	for range 12 {
		p, _ := b.acquire(t.Context(), "a", upload, lan)
		b.release(p, lan, pieceSize, true)
	}
	if g.rate <= base || g.window < 2 {
		t.Fatal("no recovery")
	}
	p, _ := b.acquire(t.Context(), "a", upload, lan)
	before := g.rate
	b.control(lan, time.Second, false)
	if g.rate >= before || g.window >= 3 {
		t.Fatal("ignored latency")
	}
	b.release(p, lan, pieceSize, true)
	g.window = 4
	g.capacity = 800 << 10
	g.rate = maxRate
	if w, rate := g.limits(upload, 60*time.Millisecond); w != 2 || rate != 6*(800<<10) {
		t.Fatalf("runaway upload %d/%d", w, rate)
	}
	b.queue = []*flowWaiter{{"a"}, {"b"}}
	b.last = "a"
	if b.first().session != "b" {
		t.Fatal("starved")
	}
	raw := make([]byte, pieceSize)
	rand.Read(raw)
	if _, ok := encodeBlock(raw); ok {
		t.Fatal("compressed noise")
	}
	if _, ok := encodeBlock(bytes.Repeat([]byte("中文 测试 0123"), 4096)); !ok {
		t.Fatal("lost compression")
	}
}
