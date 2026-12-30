// Package statusdiag reports opt-in, process-local timings. It has no access
// to request data. Only literal labels and numeric measurements cross the queue.
package statusdiag

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

type key struct{}
type label string

var epoch = time.Now()
var sequence atomic.Int64

func Enabled() bool { return os.Getenv("OCTACT_TRACE_STATUS") == "1" }

func Next() int64 { return sequence.Add(1) }

type Trace struct {
	id, parent int64
	role       label
	count      atomic.Uint32
}

type event struct {
	id, parent, us, value int64
	role, stage           label
	legacy                string
	drain                 chan struct{}
}

var (
	queue = sync.OnceValue(func() chan event {
		q := make(chan event, 512)
		go func() {
			for e := range q {
				e.write(os.Stderr)
			}
		}()
		return q
	})
	lost atomic.Uint64
)

// When enabled at startup the consumer belongs to the process, even if
// the first event is emitted inside a short-lived virtual clock.
func init() {
	if Enabled() {
		queue()
	}
}

func (e event) write(w io.Writer) {
	if e.drain != nil {
		close(e.drain)
		return
	}
	if e.legacy != "" {
		fmt.Fprintln(w, e.legacy)
		return
	}
	fmt.Fprintf(w, "octact step id=%d parent=%d role=%s us=%d event=%s value=%d lost=%d\n", e.id, e.parent, e.role, e.us, e.stage, e.value, lost.Load())
}

func submit(e event) {
	select {
	case queue() <- e:
	default:
		lost.Add(1)
	}
}

// Drain only at process exit. A blocked diagnostic sink must not stall shutdown.
func Drain() {
	if !Enabled() {
		return
	}
	done := make(chan struct{})
	select {
	case queue() <- event{drain: done}:
	default:
		return
	}
	select {
	case <-done:
	case <-time.After(100 * time.Millisecond):
	}
}

func From(ctx context.Context) *Trace {
	t, _ := ctx.Value(key{}).(*Trace)
	return t
}

func Begin(ctx context.Context, role label) (context.Context, *Trace) {
	if !Enabled() {
		return ctx, nil
	}
	t := &Trace{id: Next(), role: role}
	if p := From(ctx); p != nil {
		t.parent = p.id
	}
	t.Mark("begin")
	return context.WithValue(ctx, key{}, t), t
}

func (t *Trace) ID() int64 {
	if t == nil {
		return 0
	}
	return t.id
}

func (t *Trace) Mark(stage label) {
	if t != nil {
		t.At(stage, time.Now(), 0)
	}
}

func (t *Trace) Value(stage label, n int64) {
	if t != nil {
		t.At(stage, time.Now(), n)
	}
}

func (t *Trace) At(stage label, at time.Time, n int64) {
	if t == nil {
		return
	}
	if t.count.Add(1) > 128 {
		lost.Add(1)
		return
	}
	submit(event{id: t.id, parent: t.parent, role: t.role, stage: stage, us: at.Sub(epoch).Microseconds(), value: n})
}

// Result codes are fixed and never include the underlying error text.
func (t *Trace) Result(stage label, err error) {
	if t == nil {
		return
	}
	var n int64
	var ne interface{ Timeout() bool }
	switch {
	case err == nil:
	case errors.Is(err, context.DeadlineExceeded):
		n = 1
	case errors.Is(err, context.Canceled):
		n = 2
	case errors.Is(err, io.ErrClosedPipe) || errors.Is(err, os.ErrClosed):
		n = 3
	case errors.As(err, &ne) && ne.Timeout():
		n = 4
	default:
		n = 5
	}
	t.Value(stage, n)
}

func (t *Trace) Remaining(stage label, ctx context.Context) {
	if t == nil {
		return
	}
	if until, ok := ctx.Deadline(); ok {
		now := time.Now()
		t.At(stage, now, until.Sub(now).Microseconds())
	}
}

// Preserve the original three diagnostic lines and their integer truncation.
func Prepared(open time.Duration, ok bool, route time.Duration, seen bool) {
	submit(event{legacy: fmt.Sprintf("octact status open_ms=%d opened=%t route_ms=%d target_seen=%t", open.Milliseconds(), ok, route.Milliseconds(), seen)})
}

func Attempt(path string, used bool, elapsed time.Duration) {
	switch path {
	case "lan", "easytier", "quic":
	default:
		return
	}
	submit(event{legacy: fmt.Sprintf("octact status path=%s acquired=%t attempt_ms=%d", path, used, elapsed.Milliseconds())})
}

func Body(elapsed time.Duration, valid, expired bool) {
	submit(event{legacy: fmt.Sprintf("octact status body_ms=%d decoded=%t expired=%t", elapsed.Milliseconds(), valid, expired)})
}
