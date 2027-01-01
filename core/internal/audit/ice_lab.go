//go:build octact_native && octact_ice_lab

package audit

import "sync/atomic"

func init() {
	summaries["ice_observe"] = "回环实验观察映射"
	summaries["ice_exchange"] = "离线实验交换候选"
	summaries["ice_check"] = "离线实验核验提名"
}

// CaptureFieldFailures routes audit diagnostics to a sticky flag in a
// disposable instance. An inherited stderr pipe must not block the journal
// mutex or keep a late handler from finishing during shutdown.
func (j *Journal) CaptureFieldFailures() func() bool {
	d := new(fieldFailure)
	j.mu.Lock()
	j.diag = d
	j.mu.Unlock()
	return d.failed.Load
}

type fieldFailure struct{ failed atomic.Bool }

func (d *fieldFailure) Write(p []byte) (int, error) { d.failed.Store(true); return len(p), nil }
