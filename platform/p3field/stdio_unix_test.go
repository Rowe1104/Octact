//go:build octact_native && octact_ice_lab && (darwin || linux)

package p3field

import (
	"context"
	"io"
	"os"
	"testing"
	"time"
)

// Cancel during Poll, then make the pipe ready within the same poll slice.
// The byte must remain on the original side of the pipe.
func TestFieldCancelBeforeReady(t *testing.T) {
	for _, mode := range []string{"read", "write"} {
		t.Run(mode, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			defer w.Close()
			host := Host{}
			var filled int
			if mode == "write" {
				limit, stop := context.WithTimeout(t.Context(), 60*time.Millisecond)
				filled, err = host.WriteOutput(limit, w, make([]byte, 1<<20))
				stop()
				if filled == 0 || err != context.DeadlineExceeded {
					t.Fatal("failed to fill pipe")
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ready := make(chan error, 1)
			go func() {
				time.Sleep(4 * time.Millisecond)
				cancel()
				time.Sleep(5 * time.Millisecond)
				if mode == "read" {
					_, err := w.Write([]byte{42})
					ready <- err
				} else {
					_, err := io.ReadFull(r, make([]byte, filled))
					ready <- err
				}
			}()
			var n int
			if mode == "read" {
				n, err = host.ReadInput(ctx, r, make([]byte, 1))
			} else {
				n, err = host.WriteOutput(ctx, w, []byte{42})
			}
			if e := <-ready; e != nil {
				t.Fatal(e)
			}
			if n != 0 || err != context.Canceled {
				t.Fatalf("post-cancel %s n=%d err=%v ctx=%v", mode, n, err, ctx.Err())
			}
			if err = w.Close(); err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(r)
			if err != nil || mode == "read" && string(data) != "*" || mode == "write" && len(data) != 0 {
				t.Fatal("post-cancel data transfer")
			}
		})
	}
}
