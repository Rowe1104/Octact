//go:build octact_native && octact_ice_lab

package offlineice

import (
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// Keep tracing off the network and away from blocking console writes until
// the session is stopped. Only fixed internal labels, no remote data.
type fieldTrace struct {
	start                 time.Time
	mu                    sync.Mutex
	events                []fieldEvent
	overflow              bool
	calls, nanos, longest atomic.Int64
}

type fieldEvent struct {
	at       time.Duration
	op, step string
}

func (t *fieldTrace) record(op, step string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.events) >= 96 {
		t.overflow = true
		return
	}
	t.events = append(t.events, fieldEvent{time.Since(t.start), op, step})
}

func (t *fieldTrace) checked(start time.Time) {
	elapsed := time.Since(start).Nanoseconds()
	t.calls.Add(1)
	t.nanos.Add(elapsed)
	for n := t.longest.Load(); n < elapsed; n = t.longest.Load() {
		if t.longest.CompareAndSwap(n, elapsed) {
			break
		}
	}
}

func (t *fieldTrace) report(w io.Writer) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, ev := range t.events {
		if _, err := fmt.Fprintf(w, "timing_us=%d op=%s step=%s\n", ev.at.Microseconds(), ev.op, ev.step); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(w, "permit_calls=%d permit_total_us=%d permit_max_us=%d timing_overflow=%t\n",
		t.calls.Load(), t.nanos.Load()/1000, t.longest.Load()/1000, t.overflow)
	return err
}
