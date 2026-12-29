package node

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"octact/core/internal/localapi"
	"octact/core/internal/protocol"
)

func TestSyncRefusesClaimedIdentity(t *testing.T) {
	_, b, _ := syncPair(t)
	r := httptest.NewRequest(http.MethodPost, blockPath+"sync", strings.NewReader("{}"))
	r.Header.Set("Authorization", "Bearer "+b.store.Settings().Token)
	r.Header.Set("X-Octact-Peer", b.store.Settings().NodeID)
	rec := httptest.NewRecorder()
	b.handlePeer(rec, r)
	if rec.Code != 401 {
		t.Fatalf("unauthenticated cache access %d", rec.Code)
	}
}

func TestSyncDownloadAcrossLocalSessions(t *testing.T) {
	a, _, h := syncPair(t)
	rt, err := localapi.Client(fixture{}, a.dir)
	if err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, 10*pieceSize)
	rand.Read(raw)
	root := t.TempDir()
	src, dest := filepath.Join(root, "data"), filepath.Join(root, "new")
	saveTest(t, src, raw)
	args, _ := json.Marshal(map[string]string{"from_host": "target", "from_path": src, "to_path": dest})
	for _, explicit := range []bool{true, false} {
		pc := a.getPeerClient(h)
		pc.budget.mu.Lock()
		for i := range pc.budget.paths {
			d := pc.budget.paths[i].direction(download, time.Now())
			d.window = 1
			d.rate = 256 << 10
		}
		pc.budget.mu.Unlock()
		ctx, cancel := context.WithCancelCause(t.Context())
		complete := make(chan struct{})
		go func() { defer close(complete); _, _ = rt.Call(ctx, "mcp", "fs_transfer", args) }()
		cache := filepath.Join(a.dir, cacheDir)
		wait := func(pred func() bool) {
			t.Helper()
			for end := time.Now().Add(6 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				if pred() {
					return
				}
				if time.Now().After(end) {
					t.Fatal("timeout")
				}
			}
		}
		wait(func() bool {
			files, _ := filepath.Glob(filepath.Join(cache, "*", "*"))
			for _, name := range files {
				if len(filepath.Base(name)) == 64 {
					return true
				}
			}
			return false
		})
		if explicit {
			cancel(protocol.ErrCancelled)
		} else {
			cancel(context.Canceled)
		}
		<-complete
		wait(func() bool {
			cacheRegistry.Lock()
			defer cacheRegistry.Unlock()
			for name := range cacheRegistry.live {
				if strings.HasPrefix(name, cache) {
					return false
				}
			}
			return true
		})
		if _, err := os.Lstat(dest); !os.IsNotExist(err) {
			t.Fatal("premature publication")
		}
		files, _ := filepath.Glob(filepath.Join(cache, "*", "*"))
		if explicit && len(files) > 0 || !explicit && len(files) == 0 {
			t.Fatalf("explicit=%v retained=%d", explicit, len(files))
		}
	}
	value, err := rt.Call(t.Context(), "mcp", "fs_transfer", args)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Resumed int64 `json:"resumed_bytes"`
		Sent    int64 `json:"transferred_bytes"`
	}
	if json.Unmarshal(value, &result) != nil || result.Resumed < pieceSize || result.Resumed+result.Sent != int64(len(raw)) {
		t.Fatalf("invalid stats %s", value)
	}
	checkTest(t, dest, raw)
}

func TestSyncMutatedStagingAndInterveningWriter(t *testing.T) {
	a, _, _ := syncPair(t)
	root := t.TempDir()
	src, dst := filepath.Join(root, "a"), filepath.Join(root, "b")
	raw := bytes.Repeat([]byte{1}, pieceSize)
	saveTest(t, src, raw)
	p, err := scanSource(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	defer p.root.Close()
	for _, conflict := range []bool{false, true} {
		saveTest(t, dst, []byte("old"))
		s, err := a.receiver(t.Context(), p, "peer", src, dst)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.accept(0, raw); err != nil {
			t.Fatal(err)
		}
		want := "old"
		if conflict {
			want = "changed"
			saveTest(t, dst, []byte(want))
		} else {
			saveTest(t, filepath.Join(s.cache.path, p.pieces[0].hash), []byte("bad"))
		}
		if s.publish(t.Context()) == nil {
			t.Fatal("published after tamper or conflict")
		}
		s.cache.release(true)
		checkTest(t, dst, []byte(want))
	}
}
