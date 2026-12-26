package runtime

import (
	"encoding/json"
	"io"
	"os"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/policy"
)

// A dedicated synchronous handle avoids queuing an emergency receipt behind
// normal audit rotation, pruning or in-flight writes. The chained audit
// independently retains its usual admin.pause entry.
func (d *daemon) openReceipts() error {
	path := d.path("pause.audit")
	if native, ok := d.Host.(interface {
		OpenReceipt(string) (io.WriteCloser, error)
	}); ok {
		f, e := native.OpenReceipt(path)
		if e != nil {
			return audit.ErrAudit
		}
		d.receipts = f
		return nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE|os.O_SYNC, 0600)
	if err != nil {
		return audit.ErrAudit
	}
	if d.Host.CheckFile(path) != nil {
		f.Close()
		return audit.ErrAudit
	}
	d.receipts = f
	return nil
}

func (d *daemon) recordEmergency(g uint64) {
	now := d.blockedAt
	err := json.NewEncoder(d.receipts).Encode(object{"time_ms": now.UnixMilli(), "generation": g, "method": "admin.pause", "stage": "pause", "direction": "local", "result_code": policy.ErrPaused})
	// The platform handle and O_SYNC path both complete only after a synchronous write.
	if f, ok := d.receipts.(*os.File); ok && err == nil {
		a, e := f.Stat()
		b, ferr := os.Lstat(d.path("pause.audit"))
		if e != nil || ferr != nil || !os.SameFile(a, b) {
			err = audit.ErrAudit
		}
	}
	if err != nil {
		d.auditFailed.Store(true)
		return
	}
	if observer, ok := d.Host.(interface{ PauseDurable(time.Time, time.Time) }); ok {
		observer.PauseDurable(now, time.Now())
	}
}
