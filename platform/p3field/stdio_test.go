//go:build octact_native && octact_ice_lab

package p3field

import (
	"bytes"
	"context"
	"errors"
	"os"
	"runtime"
	"testing"
	"time"
)

// Leave all four handles open. Neither cancellation nor timeout may rely
// on the parent closing, feeding or draining either pipe.
func TestFieldPipeDeadline(t *testing.T) {
	empty, feed, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer empty.Close()
	defer feed.Close()
	drain, full, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer drain.Close()
	defer full.Close()
	host := Host{}
	data := make([]byte, 1<<20)
	start := time.Now()
	for i := range 10 {
		for _, read := range []bool{false, true} {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
			if i%2 == 1 {
				time.AfterFunc(5*time.Millisecond, cancel)
			}
			if read {
				_, err = host.ReadInput(ctx, empty, data)
			} else {
				_, err = host.WriteOutput(ctx, full, data)
			}
			if ctx.Err() == nil || !errors.Is(err, ctx.Err()) {
				cancel()
				t.Fatal("pipe escaped its deadline", err)
			}
			cancel()
		}
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("slow pipe cancellation")
	}
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	if n == len(buf) || bytes.Contains(buf[:n], []byte("p3field.transfer")) {
		t.Fatal("pending pipe operation")
	}
	t.Log("20 stopped operations, both pipes open, no remaining I/O workers")
}
