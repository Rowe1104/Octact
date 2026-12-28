package node

import (
	"context"
	"io"
	"net"
	"sync/atomic"
	"time"

	"octact/core/internal/protocol"
)

// Bound a stall, not total transfer duration. A slow stream that is still
// advancing must be able to run longer than the idle budget.
const transferIdle = 30 * time.Second

type peerConnKey struct{}

func peerConnContext(ctx context.Context, conn net.Conn) context.Context {
	return context.WithValue(ctx, peerConnKey{}, conn)
}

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
				last := w.last.Load()
				if last < 0 {
					return
				}
				remaining := idle - time.Since(w.since) + time.Duration(last)
				if remaining > 0 {
					timer.Reset(remaining)
					continue
				}
				if !w.last.CompareAndSwap(last, -1) {
					timer.Reset(time.Nanosecond)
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
	if err == io.EOF {
		// All payload has been consumed. Publication and its receipt are
		// cancellable by the caller, but no further body progress is expected.
		r.watch.last.Store(-1)
	} else if n > 0 {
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
