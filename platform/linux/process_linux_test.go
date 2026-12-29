package main

import (
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

func TestUnixManagedProcessSignalsBeforeReapAndSkipsAfterExit(t *testing.T) {
	// Case 1: Natural exit must signal process group BEFORE reaping leader, and later Kill must not signal.
	releaseExit := make(chan struct{})
	var mu sync.Mutex
	var events []string
	var reaped atomic.Bool
	var killAfterReap atomic.Bool

	mp := newUnixManagedProcess(
		43210,
		nil,
		func() error {
			<-releaseExit
			return nil
		},
		func(sig syscall.Signal) error {
			if reaped.Load() {
				killAfterReap.Store(true)
			}
			mu.Lock()
			events = append(events, "kill:"+sig.String())
			mu.Unlock()
			return nil
		},
		func() (int, error) {
			mu.Lock()
			events = append(events, "reap")
			mu.Unlock()
			reaped.Store(true)
			return 7, nil
		},
		nil,
	)

	if !mp.Running() {
		t.Fatal("expected process to be running before exit")
	}
	close(releaseExit)
	<-mp.Done()

	if mp.Running() {
		t.Fatal("expected process to be exited after Done")
	}
	code, exited := mp.ExitCode()
	if !exited || code != 7 {
		t.Fatalf("unexpected ExitCode: code=%d exited=%v", code, exited)
	}
	mu.Lock()
	gotEvents := slices.Clone(events)
	mu.Unlock()
	if len(gotEvents) != 2 || gotEvents[0] != "kill:"+unix.SIGKILL.String() || gotEvents[1] != "reap" {
		t.Fatalf("expected [kill:killed, reap], got %v", gotEvents)
	}

	// Subsequent Kill calls after reap must NOT invoke killGroup.
	if err := mp.Kill(false); err != nil {
		t.Fatal(err)
	}
	if err := mp.Kill(true); err != nil {
		t.Fatal(err)
	}
	if killAfterReap.Load() {
		t.Fatal("killGroup was invoked after leader was reaped")
	}
	mu.Lock()
	afterCount := len(events)
	mu.Unlock()
	if afterCount != 2 {
		t.Fatalf("expected no additional signals after exit, got events=%v", events)
	}

	// Case 2: Concurrent Kill racing with natural exit must NEVER signal after reap.
	for i := 0; i < 50; i++ {
		exitCh := make(chan struct{})
		var iterReaped atomic.Bool
		var iterViolation atomic.Bool
		var closeOnce sync.Once
		p := newUnixManagedProcess(
			50000+i,
			nil,
			func() error {
				<-exitCh
				return nil
			},
			func(sig syscall.Signal) error {
				if iterReaped.Load() {
					iterViolation.Store(true)
				}
				if sig == unix.SIGKILL {
					closeOnce.Do(func() { close(exitCh) })
				}
				return nil
			},
			func() (int, error) {
				iterReaped.Store(true)
				return 0, nil
			},
			nil,
		)
		p.grace = 5 * time.Millisecond
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			closeOnce.Do(func() { close(exitCh) })
		}()
		go func() {
			defer wg.Done()
			_ = p.Kill(i%2 == 0)
		}()
		wg.Wait()
		<-p.Done()
		if iterViolation.Load() {
			t.Fatalf("iteration %d: killGroup called after leader reap", i)
		}
	}
}

func TestUnixStartProcessLifecycle(t *testing.T) {
	p := platform{}
	mp, err := p.StartProcess(ports.ProcessRequest{
		Command: "echo linux-proc-ok && sleep 30",
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if string(mp.Output()) != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := mp.Kill(true); err != nil {
		t.Fatal(err)
	}
	if mp.Running() {
		t.Fatal("process still running after Kill")
	}
	// Repeating Kill after exit must be a safe no-op.
	if err := mp.Kill(true); err != nil {
		t.Fatal(err)
	}
}

func TestUnixManagedProcessDrainsOutputBeforeDone(t *testing.T) {
	ring := &ringBuffer{max: 4096}
	ioGate := make(chan struct{})
	ioStarted := make(chan struct{})
	var killCalls atomic.Int32

	mp := newUnixManagedProcess(
		61001,
		ring,
		func() error { return nil },
		func(syscall.Signal) error {
			killCalls.Add(1)
			return nil
		},
		func() (int, error) { return 0, nil },
		func() {
			close(ioStarted)
			<-ioGate
			_, _ = ring.Write([]byte("drained-before-done"))
		},
	)

	<-ioStarted
	// Even while pipe drain is still in progress after reap, Kill must NOT re-signal the reaped PID.
	killDone := make(chan struct{})
	go func() {
		_ = mp.Kill(true)
		close(killDone)
	}()
	select {
	case <-mp.Done():
		t.Fatal("Done closed before pipe output was drained")
	case <-time.After(30 * time.Millisecond):
	}
	close(ioGate)
	<-mp.Done()
	<-killDone
	if got := string(mp.Output()); got != "drained-before-done" {
		t.Fatalf("expected drained output upon Done, got %q", got)
	}
	if killCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 killGroup call (before reap), got %d", killCalls.Load())
	}
}

func TestVisibleStartUnsupported(t *testing.T) {
	for _, foreground := range []bool{false, true} {
		req := ports.ProcessRequest{Visible: true, Foreground: foreground, Argv: []string{"missing"}}
		if _, err := (platform{}).StartProcess(req); err != ports.GUIError("ERR_UNAVAILABLE") {
			t.Fatal(err)
		}
	}
}
