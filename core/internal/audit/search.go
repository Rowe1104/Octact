package audit

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"octact/core/internal/protocol"
)

type Query struct{ From, To, Direction, Subject, Method, RequestID, Result string }
type Page struct {
	Items []Record `json:"items"`
	Next  string   `json:"next_cursor"`
}
type cursor struct {
	First, Last uint64
	Tip         string
	TS          int64
	Seq         uint64
}

const stale protocol.Code = "ERR_REQUEST_CONFLICT"

func (l *Logger) token(owner string, q Query, c cursor) string {
	raw, _ := json.Marshal(c)
	mac := hmac.New(sha256.New, l.cfg.SubjectSalt)
	binding, _ := json.Marshal([]any{"octact/audit/1", owner, q, c})
	mac.Write(binding)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(raw))
}
func parseUTC(s string) (int64, bool) {
	t, e := time.Parse(time.RFC3339Nano, s)
	return t.UnixMilli(), e == nil && strings.HasSuffix(s, "Z") && t.Nanosecond()%1000000 == 0
}

// Search validates the retained chain in one pass and keeps at most 101
// matches. Only the search operation's own audit tail can extend a snapshot.
func (l *Logger) Search(owner string, q Query, token string) (Page, error) {
	page := Page{Items: make([]Record, 0, 101)}
	from, ok := parseUTC(q.From)
	to, valid := parseUTC(q.To)
	if owner == "" || !ok || !valid || from >= to || !slices.Contains([]string{"", "local", "inbound", "outbound"}, q.Direction) || q.Subject != "" && !validAnonSubject(q.Subject) || q.Result != "" && !validResultCode(q.Result) || q.RequestID != "" && !uuid.MatchString(q.RequestID) && q.RequestID != "pause" && !boundary.MatchString(q.RequestID) {
		return Page{}, protocol.ErrParams
	}
	var c cursor
	if token != "" {
		b, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || len(b) <= sha256.Size || len(b) > 512 || json.Unmarshal(b[:len(b)-sha256.Size], &c) != nil || !hmac.Equal([]byte(token), []byte(l.token(owner, q, c))) {
			return Page{}, stale
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.failed.Load() || !l.current() {
		return Page{}, ErrAudit
	}
	if l.seq == 0 {
		if token != "" {
			return Page{}, stale
		}
		return page, nil
	}
	files, err := listAuditFiles(l.cfg.Dir)
	if err != nil {
		return Page{}, ErrAudit
	}
	newer := func(a, b Record) bool { return a.TS > b.TS || a.TS == b.TS && a.Seq > b.Seq }
	matched := token == ""
	rep, err := verify(files, VerifyOptions{true}, func(r Record) {
		if token != "" {
			if r.Seq == c.Last {
				matched = r.Hash == c.Tip
			}
			if r.Seq > c.Last {
				if r.Method != "admin.audit" {
					matched = false
				}
				return
			}
			if !newer(Record{TS: c.TS, Seq: c.Seq}, r) {
				return
			}
		}
		if r.TS < from || r.TS >= to || q.Direction != "" && r.Direction != q.Direction || q.Subject != "" && r.Subject != q.Subject || q.Method != "" && r.Method != q.Method || q.RequestID != "" && r.RequestID != q.RequestID || q.Result != "" && r.ResultCode != q.Result {
			return
		}
		i, _ := slices.BinarySearchFunc(page.Items, r, func(a, b Record) int {
			if newer(a, b) {
				return -1
			}
			return 1
		})
		if i < 101 {
			if len(page.Items) == 101 {
				page.Items = page.Items[:100]
			}
			page.Items = slices.Insert(page.Items, i, r)
		}
	})
	if err != nil || rep.LastHash != l.prevHash || rep.LastSeq != l.seq {
		return Page{}, ErrAudit
	}
	if !matched || token != "" && rep.FirstSeq != c.First {
		return Page{}, stale
	}
	if token == "" {
		c = cursor{First: rep.FirstSeq, Last: rep.LastSeq, Tip: rep.LastHash}
	}
	if len(page.Items) > 100 {
		page.Items = page.Items[:100]
		last := page.Items[99]
		c.TS, c.Seq = last.TS, last.Seq
		page.Next = l.token(owner, q, c)
	}
	return page, nil
}
