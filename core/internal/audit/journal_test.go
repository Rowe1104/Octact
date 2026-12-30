package audit

import (
	"bytes"
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestJournalRedactionRotationAndRetention(t *testing.T) {
	j := NewJournal(t.TempDir())
	j.rotate = 450
	at := time.Date(2026, 7, 1, 12, 34, 56, 12, time.UTC)
	j.now = func() time.Time { return at }
	if err := os.Mkdir(j.dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"audit-2026-06-01.jsonl", "keep.jsonl"} {
		if err := os.WriteFile(filepath.Join(j.dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	secret := "octact://connect?v=2&tok=PRIVATE&mkey=SECRET"
	j.Record(DirectionInbound, secret, secret, secret, time.Second, secret)
	for i := range 4 {
		j.Record(DirectionLocal, "cli", "local", "host_status", time.Duration(i)*time.Millisecond, "")
	}
	files, _ := filepath.Glob(filepath.Join(j.dir, "audit-*.jsonl"))
	if len(files) != 5 {
		t.Fatalf("%d rotations", len(files))
	}
	if _, err := os.Stat(filepath.Join(j.dir, "keep.jsonl")); err != nil {
		t.Fatal(err)
	}
	got, err := j.Query(Filter{Direction: DirectionLocal, Since: at, Until: at, Query: "主机", Limit: 2})
	if err != nil || len(got) != 2 || got[0].Duration != 3 || got[1].Duration != 2 {
		t.Fatal(got, err)
	}
	for _, format := range []string{"jsonl", "csv"} {
		data, err := j.Export(Filter{}, format)
		if err != nil || strings.Contains(data, "PRIVATE") || strings.Contains(data, "SECRET") || strings.Contains(data, "octact://") || !strings.Contains(data, "ERR_INTERNAL") {
			t.Fatal("redaction", err)
		}
		if format == "csv" {
			rows, e := csv.NewReader(strings.NewReader(data)).ReadAll()
			if e != nil || len(rows) != 6 || len(rows[0]) != 10 {
				t.Fatal("CSV schema", e)
			}
		}
	}
}
func TestJournalWriteFailureIsDiagnostic(t *testing.T) {
	j := NewJournal(t.TempDir())
	var b bytes.Buffer
	j.diag = &b
	if err := os.WriteFile(j.dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	j.Record(DirectionLocal, "cli", "local", "host_status", 0, "")
	if !strings.Contains(b.String(), "write failed") {
		t.Fatal("missing diagnostic")
	}
	if err := os.Remove(j.dir); err != nil {
		t.Fatal(err)
	}
	j.Record(DirectionLocal, "cli", "local", "host_status", 0, "")
	if got, err := j.Query(Filter{}); err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
}

func TestIntegrationSummariesRedactUntrustedMetadata(t *testing.T) {
	j := NewJournal(t.TempDir())
	const secret = "octact://connect?tok=PRIVATE"
	for action, summary := range map[string]string{
		"setup_apply":  "安装客户端接入",
		"setup_remove": "移除客户端接入",
		"mcp":          "调用 MCP",
	} {
		j.Record(DirectionLocal, secret, secret, action, 0, secret)
		got, err := j.Query(Filter{Action: action})
		if err != nil || len(got) != 1 || got[0].Summary != summary || got[0].ErrorCode != "ERR_INTERNAL" {
			t.Fatalf("%s: unexpected event or error: %v %v", action, got, err)
		}
	}
	for _, format := range []string{"jsonl", "csv"} {
		data, err := j.Export(Filter{}, format)
		if err != nil || strings.Contains(data, "PRIVATE") || strings.Contains(data, "octact://") {
			t.Fatalf("%s: redaction failed: %v", format, err)
		}
	}
}

func TestJournalNonUTCTimezoneAcrossUTCMidnight(t *testing.T) {
	j := NewJournal(t.TempDir())
	pst := time.FixedZone("UTC-8", -8*3600)
	t1 := time.Date(2026, 12, 27, 15, 59, 59, 0, pst) // 2026-12-27T23:59:59Z
	t2 := time.Date(2026, 12, 27, 20, 41, 0, 0, pst)  // 2026-12-28T04:41:00Z
	now := t1
	j.now = func() time.Time { return now }
	j.Record(DirectionLocal, "mcp", "local", "hosts_list", 0, "")
	now = t2
	j.Record(DirectionLocal, "mcp", "local", "exec", 0, "")

	for _, name := range []string{"audit-2026-12-27.jsonl", "audit-2026-12-28.jsonl"} {
		if _, err := os.Stat(filepath.Join(j.dir, name)); err != nil {
			t.Fatalf("expected UTC-dated journal file %s: %v", name, err)
		}
	}
	got, err := j.Query(Filter{Limit: 10})
	if err != nil || len(got) != 2 || got[0].Action != "exec" || got[1].Action != "hosts_list" {
		t.Fatalf("unexpected cross-UTC-midnight query result: %+v (%v)", got, err)
	}
}

func TestDesktopFiltersApplyBeforeLimitAndExport(t *testing.T) {
	j := NewJournal(t.TempDir())
	j.Record(DirectionOutbound, "cli", "local", "exec", 0, "ERR_TIMEOUT")
	j.Record(DirectionLocal, "ui", "local", "hosts_list", 0, "ERR_TIMEOUT")
	j.Record(DirectionOutbound, "mcp", "local", "host_status", 0, "ERR_AUTH")
	j.Record(DirectionLocal, "cli", "local", "settings", 0, "")
	f := Filter{OnlyFailures: true, HideProbes: true, Limit: 1}
	rows, err := j.Query(f)
	if err != nil || len(rows) != 1 || rows[0].Action != "exec" {
		t.Fatalf("filter: %+v %v", rows, err)
	}
	for _, format := range []string{"jsonl", "csv"} {
		text, err := j.Export(f, format)
		if err != nil || !strings.Contains(text, "exec") || strings.Contains(text, "hosts_list") || strings.Contains(text, "settings") || strings.Contains(text, "host_status") {
			t.Fatalf("%s export: %v", format, err)
		}
	}
}

func TestJournalConcurrentQueryExportAndRecord(t *testing.T) {
	j := NewJournal(t.TempDir())
	for range 10 {
		j.Record(DirectionLocal, "ui", "local", "settings_update", time.Millisecond, "")
	}
	errCh := make(chan error, 32)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 10 {
				if _, err := j.Query(Filter{Limit: 50}); err != nil {
					errCh <- err
					return
				}
			}
		})
	}
	for _, format := range []string{"jsonl", "csv"} {
		wg.Go(func() {
			for range 5 {
				if _, err := j.Export(Filter{Limit: 50}, format); err != nil {
					errCh <- err
					return
				}
			}
		})
	}
	wg.Go(func() {
		for range 10 {
			j.Record(DirectionLocal, "ui", "local", "hosts_add", time.Millisecond, "")
		}
	})
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}
