package latch

import (
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type storage struct{ fail bool }

func (*storage) Lock(path string) (io.Closer, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
}
func (s *storage) Replace(tmp, dst string) error {
	if s.fail {
		return os.ErrPermission
	}
	return os.Rename(tmp, dst)
}

var ready = Checks{true, true, true, true, true, true}

func TestStopOrderResumeAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "急停 😀")
	fs := &storage{}
	var l *Latch
	var err error
	var calls atomic.Int32
	block := make(chan struct{})
	defer close(block)
	started := make(chan struct{}, 1)
	hooks := Hooks{
		Cancel: func() {
			if l.Admit(l.Generation()) != Paused || calls.Add(1) != 1 {
				t.Error("business not fenced")
			}
		},
		ClearQueues: func() {
			b, err := os.ReadFile(path)
			if err != nil || string(b) != "dirty\n" || calls.Add(1) != 2 {
				t.Error("queue order")
			}
		},
		AuditPause: func(uint64) { started <- struct{}{}; <-block },
	}
	reopen := func() {
		l, err = Open(fs, path, hooks)
		if err != nil {
			t.Fatal(err)
		}
	}
	reopen()
	if l.Admit(l.Generation()) != Paused {
		t.Fatal("fresh unconfirmed instance")
	}
	if err = l.Resume(l.Generation(), ready); err != nil {
		t.Fatal(err)
	}
	old := l.Generation()
	if l.Admit(old) != nil {
		t.Fatal("blocked")
	}
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			if err := l.Pause(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("audit not attempted")
	}
	if calls.Load() != 2 || l.Generation() != old+1 || l.Admit(old) != Paused {
		t.Fatal("non-atomic pause")
	}
	if err = l.Close(); err != nil {
		t.Fatal(err)
	}
	reopen()
	for i := range 6 {
		c := ready
		flags := []*bool{&c.NoResiduals, &c.NoQuarantinedRoots, &c.PolicyValid, &c.AuditWritable, &c.LocalAdminConfirmed, &c.IndependentStopReady}
		*flags[i] = false
		if l.Resume(l.Generation(), c) != Paused || l.Admit(l.Generation()) != Paused {
			t.Fatal(i)
		}
	}
	if l.Resume(12, ready) != Paused || l.Resume(l.Generation(), ready) != nil {
		t.Fatal("generation")
	}
	if l.Close() != nil {
		t.Fatal("clean")
	}
	reopen()
	if l.Admit(l.Generation()) != nil {
		t.Fatal("clean restart")
	}
	if l.Close() != nil {
		t.Fatal("close")
	}
}

func TestCrashAndFailedPause(t *testing.T) {
	fs := &storage{}
	path := filepath.Join(t.TempDir(), "state")
	hooks := Hooks{Cancel: func() {}, ClearQueues: func() {}, AuditPause: func(uint64) {}}
	for _, fail := range []bool{false, true} {
		l, err := Open(fs, path, hooks)
		if err != nil || l.Resume(l.Generation(), ready) != nil {
			t.Fatal(err)
		}
		if fail {
			fs.fail = true
			if l.Pause() != failure || l.Admit(l.Generation()) != Paused {
				t.Fatal("write failure")
			}
			fs.fail = false
		}
		l.lock.Close() // simulate process death without Close
		l, err = Open(fs, path, hooks)
		if err != nil || l.Admit(l.Generation()) != Paused {
			t.Fatal("unsafe restart", err)
		}
		fs.fail = true
		if l.Resume(l.Generation(), ready) != failure || l.Admit(l.Generation()) != Paused {
			t.Fatal("unsafe resume")
		}
		fs.fail = false
		l.Close()
	}
}
