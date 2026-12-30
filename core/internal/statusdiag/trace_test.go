package statusdiag

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDisabledAndConcurrentTimings(t *testing.T) {
	parent, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	old := queue
	q := make(chan event, 160)
	queue = func() chan event { return q }
	before := lost.Load()
	defer func() { queue = old; lost.Store(before) }()
	for _, v := range []string{"", "0", "true"} {
		t.Setenv("OCTACT_TRACE_STATUS", v)
		ctx, tr := Begin(parent, "named")
		tr.Mark("off")
		if ctx != parent || tr != nil || From(ctx) != nil || len(q) != 0 {
			t.Fatal("disabled tracing changed context or emitted data")
		}
	}
	t.Setenv("OCTACT_TRACE_STATUS", "1")
	ctx, tr := Begin(parent, "named")
	child, d := Begin(context.WithoutCancel(ctx), "dial")
	if From(child) != d || d.parent != tr.ID() || d.ID() == tr.ID() {
		t.Fatal("lost parent or reused ID")
	}
	<-q
	<-q
	for i, err := range []error{nil, context.DeadlineExceeded, context.Canceled, io.ErrClosedPipe, &net.DNSError{IsTimeout: true}, errors.New("地址:1234 secret-body")} {
		d.Result("tcp_return", err)
		e := <-q
		var out bytes.Buffer
		e.write(&out)
		if e.value != int64(i) || strings.Contains(out.String(), "secret") || strings.Contains(out.String(), "地址") {
			t.Fatal("wrong classification or raw diagnostic")
		}
	}
	Attempt("untrusted path", true, time.Second)
	if len(q) != 0 {
		t.Fatal("untrusted path accepted")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 32 {
				tr.Mark("sample")
			}
		})
	}
	wg.Wait()
	if len(q) != 127 || lost.Load()-before != 129 {
		t.Fatal("event limit")
	}
	cancel()
	if ctx.Err() != context.Canceled || child.Err() != nil {
		t.Fatal("cancellation changed")
	}
	for len(q) < cap(q) {
		q <- event{}
	}
	d.Mark("overflow")
	if lost.Load()-before != 130 {
		t.Fatal("full queue did not drop")
	}
}
