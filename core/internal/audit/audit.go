// Package audit implements an append-only, SHA-256 hash-chained UTF-8 JSONL
// audit log with strict field allowlisting, rotation, retention pruning, and
// fail-closed error reporting.
package audit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"octact/core/internal/protocol"
)

const (
	ErrAudit protocol.Code = "ERR_AUDIT"

	MinRotateBytes int64 = 1 << 20   // 1 MiB
	MaxRotateBytes int64 = 100 << 20 // 100 MiB
	MinMaxFiles    int   = 2
	MaxMaxFiles    int   = 100
	MinRetainDays  int   = 1
	MaxRetainDays  int   = 365

	GenesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

	filePrefix = "audit-"
	fileSuffix = ".jsonl"
)

// Direction identifies the trust boundary of an audited event.
type Direction string

const (
	DirectionLocal    Direction = "local"
	DirectionInbound  Direction = "inbound"
	DirectionOutbound Direction = "outbound"
)

// Stage identifies the lifecycle stage of an audited event.
type Stage string

const (
	StageAdmit    Stage = "admit"
	StageStart    Stage = "start"
	StageComplete Stage = "complete"
	StageDeny     Stage = "deny"
	StageCancel   Stage = "cancel"
	StagePause    Stage = "pause"
	StageResume   Stage = "resume"
	StagePolicy   Stage = "policy"
	StagePrune    Stage = "prune"
)

// Config controls audit log storage, rotation, retention, and failure callbacks.
type Config struct {
	Dir         string
	Enabled     bool
	RotateBytes int64
	MaxFiles    int
	RetainDays  int
	Now         func() time.Time
	SubjectSalt []byte
	// OnFailure is called outside the logger lock when writing, syncing, or
	// rotating fails so the caller can latch emergency stop.
	OnFailure func(error)

	// Optional fault-injection hooks for tests.
	openFile   func(name string, flag int, perm os.FileMode) (writeSyncCloser, error)
	removeFile func(name string) error
}

// DefaultConfig returns the v1 policy default audit settings for dir.
func DefaultConfig(dir string) Config {
	return Config{
		Dir:         dir,
		Enabled:     true,
		RotateBytes: 10 << 20,
		MaxFiles:    10,
		RetainDays:  30,
	}
}

// Entry is the caller-supplied input for one audit record.
// Subject is always hashed into an anonymous digest before persistence.
type Entry struct {
	Direction        Direction
	Subject          string
	Method           string
	RequestID        string
	PolicyGeneration uint64
	Stage            Stage
	DurationMS       int64
	Bytes            int64
	ResultCode       string
}

// Record is the exact whitelisted JSONL schema emitted to disk.
type Record struct {
	TS               int64  `json:"ts"`
	Seq              uint64 `json:"seq"`
	Direction        string `json:"direction"`
	Subject          string `json:"subject"`
	Method           string `json:"method"`
	RequestID        string `json:"request_id"`
	PolicyGeneration uint64 `json:"policy_generation"`
	Stage            string `json:"stage"`
	DurationMS       int64  `json:"duration_ms"`
	Bytes            int64  `json:"bytes"`
	ResultCode       string `json:"result_code"`
	PrevHash         string `json:"prev_hash"`
	Hash             string `json:"hash,omitempty"`
}

type writeSyncCloser interface {
	io.Writer
	Sync() error
	Close() error
}

// Logger is a concurrency-safe, append-only JSONL hash-chain audit writer.
type Logger struct {
	cfg Config

	mu          sync.Mutex
	closed      bool
	failed      atomic.Bool
	pending     atomic.Bool
	seq         uint64
	prevHash    string
	currentDay  string
	currentIdx  int
	currentPath string
	currentSize int64
	active      os.FileInfo
	file        writeSyncCloser
}

// AnonymizeSubject computes a non-reversible anonymous digest for subject.
// Raw identities and full public key fingerprints never appear in the output.
func (l *Logger) Subject(s string) string { return AnonymizeSubject(l.cfg.SubjectSalt, s) }

func AnonymizeSubject(salt []byte, subject string) string {
	h := sha256.New()
	h.Write([]byte("octact-audit-subject-v1\x00"))
	h.Write(salt)
	h.Write([]byte{0})
	h.Write([]byte(subject))
	sum := h.Sum(nil)
	return "sub_" + hex.EncodeToString(sum[:8])
}

func validateConfig(cfg Config) error {
	if !cfg.Enabled {
		return protocol.ErrParams
	}
	if !filepath.IsAbs(cfg.Dir) || hasControlOrInvalidUTF8(cfg.Dir) {
		return protocol.ErrParams
	}
	if cfg.RotateBytes < MinRotateBytes || cfg.RotateBytes > MaxRotateBytes {
		return protocol.ErrParams
	}
	if cfg.MaxFiles < MinMaxFiles || cfg.MaxFiles > MaxMaxFiles {
		return protocol.ErrParams
	}
	if cfg.RetainDays < MinRetainDays || cfg.RetainDays > MaxRetainDays {
		return protocol.ErrParams
	}
	return nil
}

func hasControlOrInvalidUTF8(s string) bool {
	if !utf8.ValidString(s) || strings.ContainsRune(s, utf8.RuneError) {
		return true
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func validResultCode(rc string) bool {
	if rc == "" || rc == "OK" {
		return true
	}
	_, known := protocol.Code(rc).Number()
	return known
}

func validHexHash(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func validAnonSubject(s string) bool {
	if len(s) != 20 || !strings.HasPrefix(s, "sub_") {
		return false
	}
	for i := 4; i < 20; i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func parseFileName(base string) (day string, idx int, ok bool) {
	if !strings.HasPrefix(base, filePrefix) || !strings.HasSuffix(base, fileSuffix) {
		return "", 0, false
	}
	inner := base[len(filePrefix) : len(base)-len(fileSuffix)]
	// Expected: YYYY-MM-DD-NNNN
	if len(inner) < 12 || inner[10] != '-' {
		return "", 0, false
	}
	day = inner[:10]
	if _, err := time.Parse("2006-01-02", day); err != nil {
		return "", 0, false
	}
	n, err := strconv.Atoi(inner[11:])
	if err != nil || n <= 0 {
		return "", 0, false
	}
	return day, n, true
}

func listAuditFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	type item struct {
		day  string
		idx  int
		path string
	}
	var items []item
	for _, e := range entries {
		day, idx, ok := parseFileName(e.Name())
		if !ok {
			if strings.HasPrefix(e.Name(), filePrefix) {
				return nil, ErrAudit
			}
			continue
		}
		if !e.Type().IsRegular() || e.Name() != filename(day, idx) {
			return nil, ErrAudit
		}
		items = append(items, item{day: day, idx: idx, path: filepath.Join(dir, e.Name())})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].day != items[j].day {
			return items[i].day < items[j].day
		}
		return items[i].idx < items[j].idx
	})
	paths := make([]string, len(items))
	for i, it := range items {
		paths[i] = it.path
	}
	return paths, nil
}

var uuid = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")
var boundary = regexp.MustCompile("^prune-f[1-9][0-9]*-s([1-9][0-9]*)$")

func valid(e Entry, internal bool) bool {
	switch e.Direction {
	case DirectionLocal, DirectionInbound, DirectionOutbound:
	default:
		return false
	}
	if e.Subject == "" || hasControlOrInvalidUTF8(e.Subject) || e.DurationMS < 0 || e.Bytes < 0 || !validResultCode(e.ResultCode) {
		return false
	}
	switch e.Stage {
	case StagePrune:
		return internal && e.Method == "audit.prune" && boundary.MatchString(e.RequestID)
	case StageAdmit, StageStart, StageComplete, StageDeny, StageCancel, StagePause, StageResume, StagePolicy:
	default:
		return false
	}
	if e.RequestID != "" && !uuid.MatchString(e.RequestID) && !(e.Method == "admin.pause" && e.RequestID == "pause") {
		return false
	}
	switch e.Method {
	case "admin.pause", "admin.resume", "admin.serve", "admin.invite", "admin.approve", "admin.reject", "admin.grant", "admin.revoke", "admin.forget", "admin.pair", "admin.policy", "admin.inspect", "admin.identity", "admin.pending", "admin.peers", "admin.audit":
		return true
	default:
		return protocol.KnownMethod(e.Method)
	}
}

func filename(day string, i int) string {
	return fmt.Sprintf("%s%s-%04d%s", filePrefix, day, i, fileSuffix)
}

// Open assumes exclusive instance ownership and an ACL-protected directory.
// A separate local tip detects whole-line truncation, not coordinated rewrites.
func Open(c Config) (logger *Logger, err error) {
	if err = validateConfig(c); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil && c.OnFailure != nil {
			c.OnFailure(ErrAudit)
		}
	}()
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.openFile == nil {
		c.openFile = func(p string, flags int, m os.FileMode) (writeSyncCloser, error) { return os.OpenFile(p, flags, m) }
	}
	if c.removeFile == nil {
		c.removeFile = os.Remove
	}
	c.SubjectSalt = append([]byte(nil), c.SubjectSalt...)
	st, err := os.Lstat(c.Dir)
	if err != nil || !st.IsDir() {
		return nil, ErrAudit
	}
	files, err := listAuditFiles(c.Dir)
	if err != nil {
		return nil, ErrAudit
	}
	l := &Logger{cfg: c, prevHash: GenesisHash}
	tipPath := filepath.Join(c.Dir, tipFile)
	if len(files) == 0 {
		if _, err = os.Lstat(tipPath); !os.IsNotExist(err) {
			return nil, ErrAudit
		}
		if err = l.create(c.Now().UTC().Format(time.DateOnly), 1); err != nil {
			return nil, ErrAudit
		}
		if err = l.tip(); err != nil {
			l.file.Close()
			return nil, ErrAudit
		}
	} else {
		p := files[len(files)-1]
		info, err := os.Lstat(p)
		if err != nil {
			return nil, ErrAudit
		}
		if len(files) == 1 && info.Size() == 0 {
			if !checkTip(c.Dir, GenesisHash) {
				return nil, ErrAudit
			}
		} else {
			rep, err := VerifyFiles(files, VerifyOptions{AllowPrunedPrefix: true})
			if err != nil {
				return nil, ErrAudit
			}
			l.prevHash, l.seq = rep.LastHash, rep.LastSeq
		}
		l.currentDay, l.currentIdx, _ = parseFileName(filepath.Base(p))
		l.currentPath, l.currentSize, l.active = p, info.Size(), info
		l.file, err = c.openFile(p, os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return nil, ErrAudit
		}
	}
	return l, nil
}

func (l *Logger) create(day string, i int) error {
	p := filepath.Join(l.cfg.Dir, filename(day, i))
	f, err := l.cfg.openFile(p, os.O_APPEND|os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return ErrAudit
	}
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return ErrAudit
	}
	l.active = info
	l.currentIdx, l.currentDay, l.currentSize, l.file, l.currentPath = i, day, 0, f, p
	return nil
}

func (l *Logger) tip() error {
	f, err := os.OpenFile(filepath.Join(l.cfg.Dir, tipFile), os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return ErrAudit
	}
	if _, err = f.WriteString(l.prevHash); err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil {
		return ErrAudit
	}
	return nil
}

func (l *Logger) record(e Entry, t time.Time) (Record, []byte) {
	r := Record{t.UnixMilli(), l.seq + 1, string(e.Direction), AnonymizeSubject(l.cfg.SubjectSalt, e.Subject), e.Method, e.RequestID, e.PolicyGeneration, string(e.Stage), e.DurationMS, e.Bytes, e.ResultCode, l.prevHash, ""}
	r.Hash = digest(r)
	b, _ := json.Marshal(r)
	return r, append(b, '\n')
}

func digest(r Record) string {
	r.Hash = ""
	data, _ := json.Marshal(r)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (l *Logger) write(r Record, b []byte) error {
	if r.Seq == 0 {
		return ErrAudit
	}
	if n, err := l.file.Write(b); err != nil || n != len(b) || l.file.Sync() != nil {
		return ErrAudit
	}
	l.currentSize += int64(len(b))
	l.seq, l.prevHash = r.Seq, r.Hash
	return l.tip()
}

// Validate and record the deletion boundary before removing any old segment.
func (l *Logger) rotate(now time.Time, generation uint64) error {
	paths, err := listAuditFiles(l.cfg.Dir)
	if err != nil || len(paths) == 0 || paths[len(paths)-1] != l.currentPath {
		return ErrAudit
	}
	day := now.Format(time.DateOnly)
	index := 1
	if day == l.currentDay {
		index = l.currentIdx + 1
	}
	if l.file.Close() != nil {
		return ErrAudit
	}
	l.file = nil
	if l.currentSize == 0 {
		if l.cfg.removeFile(l.currentPath) != nil {
			return ErrAudit
		}
		paths = paths[:len(paths)-1]
	}
	cutoff := now.AddDate(0, 0, 1-l.cfg.RetainDays).Format(time.DateOnly)
	n := 0
	var size int64
	for i, p := range paths {
		d, _, _ := parseFileName(filepath.Base(p))
		if d >= cutoff && len(paths)-i < l.cfg.MaxFiles {
			break
		}
		st, err := os.Stat(p)
		if err != nil {
			return ErrAudit
		}
		size += st.Size()
		n++
	}
	if n == 0 {
		return l.create(day, index)
	}
	rep, err := VerifyFiles(paths, VerifyOptions{AllowPrunedPrefix: true})
	if err != nil || rep.LastHash != l.prevHash {
		return ErrAudit
	}
	tail, err := readSegment(paths[n-1], func(Record) error { return nil })
	if err != nil || l.create(day, index) != nil {
		return ErrAudit
	}
	e := Entry{Direction: DirectionLocal, Subject: "system", Method: "audit.prune", Stage: StagePrune, RequestID: fmt.Sprintf("prune-f%d-s%d", n, tail.Seq), Bytes: size, PolicyGeneration: generation, ResultCode: "OK"}
	if l.write(l.record(e, now)) != nil {
		return ErrAudit
	}
	for _, p := range paths[:n] {
		if l.cfg.removeFile(p) != nil {
			return ErrAudit
		}
	}
	return nil
}

// An unlinked, truncated or replaced file must not become an invisible
// audit sink. The private directory still requires exclusive ownership.
func (l *Logger) current() bool {
	st, err := os.Lstat(l.currentPath)
	return err == nil && st.Mode().IsRegular() && st.Size() == l.currentSize && os.SameFile(st, l.active) && checkTip(l.cfg.Dir, l.prevHash)
}

func (l *Logger) appendLocked(e Entry) (Record, error) {
	t := l.cfg.Now().UTC()
	day := t.Format(time.DateOnly)
	if day < l.currentDay || !l.current() {
		return Record{}, ErrAudit
	}
	r, b := l.record(e, t)
	if day != l.currentDay || l.currentSize+int64(len(b)) > l.cfg.RotateBytes {
		if l.rotate(t, e.PolicyGeneration) != nil {
			return Record{}, ErrAudit
		}
		r, b = l.record(e, t)
	}
	if l.write(r, b) != nil {
		return Record{}, ErrAudit
	}
	return r, nil
}

func (l *Logger) finish(err error) {
	notify := err != nil && !l.failed.Swap(true)
	l.mu.Unlock()
	if notify && l.cfg.OnFailure != nil {
		l.cfg.OnFailure(ErrAudit)
	}
}

func (l *Logger) Append(e Entry) (Record, error) {
	if !valid(e, false) {
		return Record{}, protocol.ErrParams
	}
	l.mu.Lock()
	if l.closed || l.failed.Load() {
		l.finish(ErrAudit)
		return Record{}, ErrAudit
	}
	r, err := l.appendLocked(e)
	l.finish(err)
	return r, err
}

// RecordPauseBestEffort schedules at most one outstanding write. Never
// waits for the disk, the writer lock, or the failure callback.
func (l *Logger) RecordPauseBestEffort(gen uint64, reason protocol.Code) error {
	if l == nil || l.failed.Load() || !l.pending.CompareAndSwap(false, true) {
		return ErrAudit
	}
	go func() {
		defer l.pending.Store(false)
		if reason == "" || !validResultCode(string(reason)) {
			reason = "ERR_REMOTE_PAUSED"
		}
		_, _ = l.Append(Entry{Direction: DirectionLocal, Subject: "system", Method: "admin.pause", Stage: StagePause, RequestID: "pause", PolicyGeneration: gen, ResultCode: string(reason)})
	}()
	return nil
}

func (l *Logger) CheckWritable() error {
	l.mu.Lock()
	var err error
	if l.closed || l.failed.Load() || l.file.Sync() != nil || !l.current() {
		err = ErrAudit
	}
	l.finish(err)
	return err
}

func (l *Logger) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	var err error
	if l.file != nil && l.file.Close() != nil {
		err = ErrAudit
	}
	l.finish(err)
	return err
}

// UpdateLimits changes only retention and rotation at a policy boundary.
// Directory, subject salt, open handles and the chain tip remain unchanged.
func (l *Logger) UpdateLimits(size int64, files, days int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := l.cfg
	next.RotateBytes, next.MaxFiles, next.RetainDays = size, files, days
	if l.closed || l.failed.Load() || validateConfig(next) != nil {
		return ErrAudit
	}
	l.cfg.RotateBytes, l.cfg.MaxFiles, l.cfg.RetainDays = size, files, days
	return nil
}
