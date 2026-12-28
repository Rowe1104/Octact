package node

import (
	"context"
	"io"
	"sync/atomic"
	"time"

	"octact/core/internal/protocol"
)

// Bound a stall, not total transfer duration. A slow stream that is still
// advancing must be able to run longer than the idle budget.
const transferIdle = 30 * time.Second

type transferWatch struct {
	since  time.Time
	last   atomic.Int64
	cancel context.CancelCauseFunc
	done   chan struct{}
}

func watchTransfer(parent context.Context, idle time.Duration, interrupt func()) (context.Context, *transferWatch) {
	ctx, cancel := context.WithCancelCause(parent)
	w := &transferWatch{since: time.Now(), cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(w.done)
		timer := time.NewTimer(idle)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				remaining := idle - time.Since(w.since) + time.Duration(w.last.Load())
				if remaining > 0 {
					timer.Reset(remaining)
					continue
				}
				cancel(protocol.ErrTimeout)
				if interrupt != nil {
					interrupt()
				}
				return
			}
		}
	}()
	return ctx, w
}

func (w *transferWatch) stop() {
	w.cancel(nil)
	<-w.done
}

type watchedBody struct {
	io.ReadCloser
	watch *transferWatch
}

func (r watchedBody) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if n > 0 {
		r.watch.last.Store(int64(time.Since(r.watch.since)))
	}
	return n, err
}

type watchedWriter struct {
	io.Writer
	watch *transferWatch
}

func (w watchedWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if n > 0 {
		w.watch.last.Store(int64(time.Since(w.watch.since)))
	}
	return n, err
}
