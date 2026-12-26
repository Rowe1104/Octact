package policy

import (
	"sync"
	"sync/atomic"
)

// Store starts closed. All business checks read one immutable generation.
// Never copy a Store after use.
type Store struct {
	reload  sync.Mutex
	current atomic.Pointer[state]
}

type state struct {
	snapshot      *Snapshot
	generation    uint64
	valid, paused bool
	changed       chan struct{}
}

// Status exposes diagnostic values only. Enabled and Listen reflect the last
// valid configuration, even when business is locked. They never start a listener.
type Status struct {
	Generation             uint64
	Valid, Paused, Enabled bool
	Listen                 string
}

func (s *Store) Inspect() Status {
	st := s.current.Load()
	if st == nil {
		return Status{}
	}
	result := Status{Generation: st.generation, Valid: st.valid, Paused: st.paused}
	if st.snapshot != nil {
		result.Enabled = st.snapshot.config.Server.Enabled
		result.Listen = st.snapshot.config.Server.Listen
	}
	return result
}

// Apply serializes reloads. Pass nil on a failed platform read. Invalid input
// retains the prior snapshot for diagnostics and latches pause across repairs.
func (s *Store) Apply(data []byte) error {
	s.reload.Lock()
	defer s.reload.Unlock()
	snap, err := Parse(data)
	s.publish(snap, err != nil)
	return err
}

// Pause latches immediately without waiting for parsing. Persistence, work
// cancellation and a trusted local resume procedure belong to the runtime.
func (s *Store) Pause() { s.publish(nil, false) }

func (s *Store) publish(snap *Snapshot, invalid bool) {
	for {
		old := s.current.Load()
		var next state
		if old != nil {
			next = *old
		}
		next.generation++
		next.changed = make(chan struct{})
		if snap != nil {
			next.snapshot = snap
			next.valid = true
		} else {
			next.paused = true
			if invalid {
				next.valid = false
			}
		}
		if s.current.CompareAndSwap(old, &next) {
			if old != nil {
				close(old.changed)
			}
			return
		}
	}
}

// Repair installs a checked snapshot for recovery while the independent
// instance latch is closed. It does not activate transport or release stop.
func (s *Store) Repair(raw []byte) error {
	s.reload.Lock()
	defer s.reload.Unlock()
	snap, err := Parse(raw)
	if err != nil {
		return err
	}
	old := s.current.Load()
	var gen uint64
	if old != nil {
		gen = old.generation
	}
	if !s.current.CompareAndSwap(old, &state{snapshot: snap, generation: gen + 1, valid: true, changed: make(chan struct{})}) {
		return ErrPaused
	}
	if old != nil {
		close(old.changed)
	}
	return nil
}
