package audit

import (
	"testing"
	"time"
)

func TestSearchRotated(t *testing.T) {
	cfg := DefaultConfig(t.TempDir())
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cfg.Now = func() time.Time { return clock }
	cfg.SubjectSalt = []byte("audit-test-salt")
	l, e := Open(cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	appendOne := func(i int) {
		entry := Entry{Direction: DirectionLocal, Subject: "one", Method: "node.status", Stage: StageComplete, ResultCode: "OK", PolicyGeneration: 1}
		if i%2 == 1 {
			entry.Direction = DirectionInbound
			entry.Method = "process.kill"
			entry.Subject = "two"
			entry.RequestID = testUUID
			entry.ResultCode = "ERR_SCOPE_DENIED"
		}
		if i%3 == 0 {
			entry.Direction = DirectionOutbound
		}
		if _, e := l.Append(entry); e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i <= 210; i++ {
		if i == 105 || i == 210 {
			clock = clock.Add(24 * time.Hour)
		}
		appendOne(i)
	}
	q := Query{From: "2026-01-01T00:00:00.000Z", To: "2026-01-03T00:00:00.000Z"}
	token := ""
	seq := 210
	var first string
	for _, count := range []int{100, 100, 10} {
		page, e := l.Search("admin", q, token)
		if e != nil || len(page.Items) != count {
			t.Fatal(e, len(page.Items))
		}
		for _, r := range page.Items {
			if int(r.Seq) != seq {
				t.Fatal(seq, r.Seq)
			}
			seq--
		}
		token = page.Next
		if first == "" {
			first = token
		}
	}
	if seq != 0 || token != "" || first == "" {
		t.Fatal(seq)
	}
	filtered := q
	filtered.Direction = "inbound"
	filtered.Subject = AnonymizeSubject(cfg.SubjectSalt, "two")
	filtered.Method = "process.kill"
	filtered.Result = "ERR_SCOPE_DENIED"
	filtered.RequestID = testUUID
	page, e := l.Search("admin", filtered, "")
	if e != nil || len(page.Items) != 70 {
		t.Fatal(e, len(page.Items))
	}
	reject := func(owner string, q Query, c string) {
		if _, e := l.Search(owner, q, c); e != stale {
			t.Fatal(e)
		}
	}
	reject("other", q, first)
	reject("admin", q, first+"x")
	reject("admin", filtered, first)
	appendOne(0)
	reject("admin", q, first)
	t.Log("3 UTC segments, 210 matches, equal timestamps, pages 100/100/10, cross-filter 70, owner/tamper/filter/stale rejected")
}
