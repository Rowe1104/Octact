package node

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestSyncModeOnlyChange(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	data := make([]byte, blockSize)
	saveTest(t, src, data)
	saveTest(t, dst, data)
	p, err := scanSource(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	defer p.root.Close()
	// Exercise the planning decision even on filesystems without Unix mode bits.
	for _, mode := range []int64{0600, 0700, 0600} {
		p.Entries[0].Mode = mode
		old, err := os.Stat(dst)
		if err != nil {
			t.Fatal(err)
		}
		s := syncReceiver{plan: p, have: make([]byte, len(p.pieces))}
		if err := s.inspect(t.Context(), dst); err != nil {
			t.Fatal(err)
		}
		if s.unchanged[0] != (old.Mode().Perm()&0111 == os.FileMode(mode)&0111) || s.have[0] != 1 {
			t.Fatalf("mode %o: unchanged=%v have=%v", mode, s.unchanged, s.have)
		}
		if err := s.publish(t.Context()); err != nil {
			t.Fatal(err)
		}
		checkTest(t, dst, data)
		info, err := os.Stat(dst)
		if err != nil {
			t.Fatal(err)
		}
		if old.Mode().Perm()&077 == 0 && info.Mode().Perm() != os.FileMode(mode) {
			t.Fatalf("got %o want %o", info.Mode().Perm(), mode)
		}
	}
}

func TestFlowControlExecutionTime(t *testing.T) {
	res := &http.Response{Header: make(http.Header)}
	const rtt = 60 * time.Millisecond
	for _, bad := range []string{"", "-1", "overflow", "9223372036854775807", "1060000"} {
		res.Header.Set(executionHeader, bad)
		if networkTime(res, time.Second+rtt) != time.Second+rtt {
			t.Fatal(bad)
		}
	}
	res.Header.Set(executionHeader, "1000000")
	var b flowBudget
	b.control(direct, rtt, false)
	p, err := b.acquire(t.Context(), "up", upload, direct)
	if err != nil {
		t.Fatal(err)
	}
	d := &b.paths[direct].directions[upload]
	for range 16 {
		b.control(direct, networkTime(res, time.Second+rtt), false)
	}
	if d.rate != p.rate || !d.quietUntil.IsZero() {
		t.Fatal("execution time triggered backoff")
	}
	b.control(direct, networkTime(res, 1400*time.Millisecond), false)
	if d.rate >= p.rate || d.quietUntil.IsZero() {
		t.Fatal("missed network congestion")
	}
	b.release(p, direct, pieceSize, true)
}

func TestFlowRecoveryAndPathIsolation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var b flowBudget
		b.control(direct, 50*time.Millisecond, false)
		take := func(f traffic, path peerPath) permit {
			p, err := b.acquire(t.Context(), "file", f, path)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		up := &b.paths[direct].directions[upload]
		for range 12 {
			p := take(upload, direct)
			time.Sleep(time.Second)
			b.release(p, direct, pieceSize, false)
		}
		if up.rate != minRate || up.window != 1 {
			t.Fatal("missing backoff")
		}
		for range 48 {
			p := take(upload, direct)
			// A delivered block includes its own service time and local pacing.
			time.Sleep(150*time.Millisecond + time.Second*(pieceSize-8192)/time.Duration(p.rate))
			b.release(p, direct, pieceSize, true)
		}
		if up.rate < 1<<20 || up.window < 2 {
			t.Fatalf("stuck after recovery %+v", up)
		}
		snapshot := *up
		for range 8 {
			p := take(download, direct)
			b.control(direct, time.Second, true)
			time.Sleep(400 * time.Millisecond)
			b.release(p, direct, pieceSize, false)
		}
		if *up != snapshot {
			t.Fatal("download changed upload history")
		}
		b.control(lan, time.Millisecond, false)
		if p := take(upload, lan); p.rate != 32<<20 {
			t.Fatal("inherited tunnel history")
		} else {
			b.release(p, lan, pieceSize, true)
		}
		pending := take(upload, direct)
		b.promoted(90*time.Millisecond, true)
		b.release(pending, direct, pieceSize, false)
		if up.rate != 0 || b.reserved != 0 {
			t.Fatal("retired connection trained new path")
		}
		p := take(upload, direct)
		b.release(p, direct, pieceSize, false)
		time.Sleep(flowIdle)
		p = take(upload, direct)
		if p.rate != 192<<10 || up.capacity != 0 || !up.quietUntil.IsZero() || b.paths[direct].floor != 0 {
			t.Fatalf("stale history %+v", up)
		}
		b.release(p, direct, pieceSize, true)
	})
}

func TestFlowSharedCreditAndFairness(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var b flowBudget
		for _, f := range []traffic{upload, download} {
			b.paths[lan].direction(f, time.Now()).window = 2
		}
		take := func(id string, f traffic) permit {
			p, err := b.acquire(t.Context(), id, f, lan)
			if err != nil {
				t.Error(err)
			}
			return p
		}
		first := take("A", upload)
		second := take("A", upload)
		waiting := make(chan permit, 2)
		go func() { waiting <- take("A", upload) }()
		synctest.Wait()
		go func() { waiting <- take("B", download) }()
		synctest.Wait()
		if len(waiting) != 0 || b.reserved != budgetUnits {
			t.Fatal("exceeded shared credit")
		}
		b.control(lan, 20*time.Millisecond, false)
		b.release(first, lan, pieceSize, true)
		synctest.Wait()
		if len(waiting) != 1 {
			t.Fatal("wrong admission count")
		}
		other := <-waiting
		if other.flow != download {
			t.Fatal("session starved")
		}
		b.release(second, lan, pieceSize, true)
		b.release(other, lan, pieceSize, true)
		b.release(<-waiting, lan, pieceSize, true)
		if b.reserved != 0 {
			t.Fatal("leaked budget")
		}
	})
}

func TestFlowPacingBoundedBursts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &pacedReader{ctx: t.Context(), src: bytes.NewReader(make([]byte, pieceSize)), rate: minRate}
		start := time.Now()
		if n, err := io.Copy(io.Discard, r); err != nil || n != pieceSize {
			t.Fatal(n, err)
		}
		if elapsed := time.Since(start); elapsed != 875*time.Millisecond {
			t.Fatalf("waited %v", elapsed)
		}
	})
}

func TestFlowCleanStartRequiresLowDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			delay time.Duration
			want  int
		}{
			{70 * time.Millisecond, 384 << 10},
			{170 * time.Millisecond, 192 << 10},
			{350 * time.Millisecond, 128 << 10},
		} {
			var g flowBudget
			g.control(lan, 60*time.Millisecond, false)
			p, err := g.acquire(t.Context(), "file", upload, lan)
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(tc.delay + time.Second*(pieceSize-8192)/time.Duration(p.rate))
			g.release(p, lan, pieceSize, true)
			if got := g.paths[lan].directions[upload].rate; got != tc.want {
				t.Fatalf("delay %v: rate %d, want %d", tc.delay, got, tc.want)
			}
		}
	})
}
