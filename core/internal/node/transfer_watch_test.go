package node

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/internal/protocol"
)

func TestTransferProgressResetsIdleBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		interrupted := false
		ctx, w := watchTransfer(t.Context(), transferIdle, func() { interrupted = true })
		defer w.stop()
		src := watchedBody{io.NopCloser(bytes.NewReader([]byte("abc"))), w}
		dst := watchedWriter{io.Discard, w}
		for i := range 6 {
			time.Sleep(transferIdle * 3 / 4)
			var n int
			var e error
			if i%2 == 0 {
				n, e = src.Read(make([]byte, 1))
			} else {
				n, e = dst.Write([]byte("a"))
			}
			if n != 1 || e != nil || ctx.Err() != nil {
				t.Fatalf("progress %d aborted: %v", i, ctx.Err())
			}
		}
		time.Sleep(transferIdle + time.Second)
		synctest.Wait()
		if context.Cause(ctx) != protocol.ErrTimeout || !interrupted {
			t.Fatal("stalled stream not interrupted")
		}
	})
}

func TestTransferCancellationStopsTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		parent, cancel := context.WithCancel(t.Context())
		ctx, w := watchTransfer(parent, transferIdle, func() { t.Error("interrupt after cancellation") })
		cancel()
		w.stop()
		time.Sleep(2 * transferIdle)
		if context.Cause(ctx) != context.Canceled {
			t.Fatalf("cause: %v", context.Cause(ctx))
		}
	})
}
func TestTransferFailedDialReportsTransportError(t *testing.T) {
	_, client, _ := launch(t)
	peer, remote, shutdown := launch(t)
	code := callJSON(t, remote, "connection_code", map[string]any{})["code"].(string)
	callJSON(t, client, "hosts_add", map[string]any{"alias": "dst", "code": code})
	shutdown()
	<-peer.Done()
	path := filepath.Join(t.TempDir(), "中文 & 286")
	if err := os.WriteFile(path, make([]byte, 256<<10), 0600); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"from_path": path, "to_host": "dst", "to_path": path + ".out"})
	if _, err := client.Call(t.Context(), "cli", "fs_transfer", raw); err == nil || err.Error() != protocol.ErrUnreachable.Error() {
		t.Fatalf("dial error masked by pipe failure: %v", err)
	}
}
