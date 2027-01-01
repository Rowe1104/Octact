//go:build octact_native && octact_ice_lab

package audit

import (
	"os"
	"testing"
)

func TestFieldJournalFailure(t *testing.T) {
	j := NewJournal(t.TempDir())
	failed := j.CaptureFieldFailures()
	if failed() {
		t.Fatal("spurious failure")
	}
	if err := os.WriteFile(j.dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	j.Record(DirectionLocal, "cli", "local", "invite_revoke", 0, "")
	if err := os.Remove(j.dir); err != nil {
		t.Fatal(err)
	}
	j.Record(DirectionLocal, "cli", "local", "invite_revoke", 0, "")
	if !failed() {
		t.Fatal("lost audit failure")
	}
}
