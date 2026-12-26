// Package latch fences all business dispatch for one instance. Server
// enablement belongs to policy. Turning it off can never release a latch.
package latch

import (
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

const (
	Paused      protocol.Code = "ERR_REMOTE_PAUSED"
	failure     protocol.Code = "ERR_IO"
	unavailable protocol.Code = "ERR_UNAVAILABLE"
)

type Hooks struct {
	// Synchronous, bounded cancellation signals. Do not wait for completion
	// or reenter a transition. Residual work must be checked independently.
	Cancel      func()
	ClearQueues func()
	// Receives the invalidated generation's successor. Never awaited.
	AuditPause func(uint64)
	// Receipt runs after fencing, on the persistence worker, ahead of other writes.
	Receipt func(uint64)
}

type Checks struct {
	NoResiduals, NoQuarantinedRoots, PolicyValid, AuditWritable, LocalAdminConfirmed, IndependentStopReady bool
}

// Odd values are paused. An admission ticket is valid only within the
// issuing instance and while its exact even generation remains current.
type Latch struct {
	state    atomic.Uint64
	mu       sync.Mutex
	fs       ports.StateFS
	lock     io.Closer
	path     string
	hooks    Hooks
	auditing atomic.Bool
	pauseErr error
	resuming atomic.Bool

	stop chan struct{}
}

// Open accepts only a clean shutdown of a running instance as unpaused.
// Missing, damaged, paused and dirty markers all require explicit Resume.
func Open(fs ports.StateFS, path string, h Hooks) (*Latch, error) {
	if fs == nil || !filepath.IsAbs(path) || h.Cancel == nil || h.ClearQueues == nil || h.AuditPause == nil {
		return nil, unavailable
	}
	lock, err := fs.Lock(path + ".lock")
	if err != nil {
		return nil, unavailable
	}
	l := &Latch{fs: fs, path: path, hooks: h, lock: lock, stop: make(chan struct{})}
	l.state.Store(1)
	st, err := os.Lstat(path)
	if err == nil {
		if !st.Mode().IsRegular() || st.Size() > 32 {
			lock.Close()
			return nil, failure
		}
		b, err := os.ReadFile(path)
		if err != nil {
			lock.Close()
			return nil, failure
		}
		if string(b) == "clean\n" {
			l.state.Store(2)
		}
	} else if !os.IsNotExist(err) {
		lock.Close()
		return nil, failure
	}
	// Persist before returning a usable instance. An unsuccessful Pause can
	// never expose the previous clean marker after a crash.
	if ports.SaveState(fs, path, []byte("dirty\n")) != nil {
		lock.Close()
		return nil, failure
	}
	return l, nil
}

func (l *Latch) Generation() uint64 { return l.state.Load() }

// Admit is common to inbound, pairing, local and outbound dispatch.
// Repeat with the original generation at every action and block boundary.
func (l *Latch) Admit(generation uint64) error {
	if generation == 0 || generation&1 != 0 || l.state.Load() != generation {
		return Paused
	}
	return nil
}

// Trip returns as soon as new work is fenced and cancellation is signalled.
// Open has already persisted a dirty marker. Resume and Close wait for
// publication of the explicit paused marker even when the disk stalls.
func (l *Latch) Trip() {
	if l.Generation()&1 != 0 && !l.resuming.Load() {
		return
	}
	l.mu.Lock()
	if !l.tripLocked() {
		l.mu.Unlock()
		return
	}
	go func() { defer l.mu.Unlock(); l.persistLocked() }()
}

// Watch returns the cancellation edge for this ticket, including orderly shutdown.
func (l *Latch) Watch(generation uint64) (<-chan struct{}, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.Admit(generation); err != nil {
		return nil, err
	}
	return l.stop, nil
}

func (l *Latch) Pause() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lock == nil {
		return unavailable
	}
	if l.tripLocked() {
		l.persistLocked()
	}
	return l.pauseErr
}
func (l *Latch) tripLocked() bool {
	g := l.Generation()
	if l.lock == nil || g&1 != 0 {
		return false
	}
	l.state.Store(g + 1)
	close(l.stop)
	l.hooks.Cancel()
	l.hooks.ClearQueues()

	return true
}
func (l *Latch) persistLocked() {
	g := l.Generation()
	if l.hooks.Receipt != nil {
		l.hooks.Receipt(g)
	}
	if l.auditing.CompareAndSwap(false, true) {
		go func() { defer l.auditing.Store(false); l.hooks.AuditPause(g) }()
	}
	if ports.SaveState(l.fs, l.path, []byte("paused\n")) != nil {
		l.pauseErr = failure
	}
}

// Resume is called by trusted local administration after fresh checks
// for this paused generation. No old ticket, task or connection is renewed.
func (l *Latch) Resume(generation uint64, c Checks) error {
	l.mu.Lock()
	l.resuming.Store(true)
	defer l.resuming.Store(false)
	defer l.mu.Unlock()
	if l.lock == nil || generation != l.Generation() || generation&1 == 0 || !c.NoResiduals || !c.NoQuarantinedRoots || !c.PolicyValid || !c.AuditWritable || !c.LocalAdminConfirmed || !c.IndependentStopReady {
		return Paused
	}
	if ports.SaveState(l.fs, l.path, []byte("dirty\n")) != nil {
		return failure
	}
	l.pauseErr = nil
	l.stop = make(chan struct{})
	l.state.Store(generation + 1)
	return nil
}

// Close is for orderly shutdown after all dispatch and stop sources have
// drained. A paused instance never writes a clean marker.
func (l *Latch) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lock == nil {
		return nil
	}
	g := l.Generation()
	var err error
	if g&1 == 0 {
		l.state.Store(g + 1)
		close(l.stop)
		if ports.SaveState(l.fs, l.path, []byte("clean\n")) != nil {
			err = failure
		}
	}
	if l.lock.Close() != nil {
		err = failure
	}
	l.lock = nil
	return err
}
