package audit

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/protocol"
)

const testUUID = "0194b1e8-8f2a-7d3c-9c12-4a2b3c4d5e6f"

type faultFile struct {
	*os.File
	failWrite atomic.Bool
	failSync  atomic.Bool
}

func (f *faultFile) Write(p []byte) (int, error) {
	if f.failWrite.Load() {
		return 0, errors.New("injected disk full")
	}
	return f.File.Write(p)
}

func (f *faultFile) Sync() error {
	if f.failSync.Load() {
		return errors.New("injected fsync failure")
	}
	return f.File.Sync()
}

func TestConfigValidation(t *testing.T) {
	dir := t.TempDir()
	base := DefaultConfig(dir)

	cases := []struct {
		name   string
		mutate func(*Config)
	}{
		{"disabled", func(c *Config) { c.Enabled = false }},
		{"empty_dir", func(c *Config) { c.Dir = "" }},
		{"ctrl_dir", func(c *Config) { c.Dir = dir + "\n" }},
		{"rotate_too_small", func(c *Config) { c.RotateBytes = MinRotateBytes - 1 }},
		{"rotate_too_large", func(c *Config) { c.RotateBytes = MaxRotateBytes + 1 }},
		{"max_files_low", func(c *Config) { c.MaxFiles = 1 }},
		{"max_files_high", func(c *Config) { c.MaxFiles = 101 }},
		{"retain_low", func(c *Config) { c.RetainDays = 0 }},
		{"retain_high", func(c *Config) { c.RetainDays = 366 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			tc.mutate(&c)
			if l, err := Open(c); err == nil || l != nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestHashChainRotationAndReopen(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 25, 23, 59, 59, 0, time.UTC)

	cfg := DefaultConfig(dir)
	cfg.RotateBytes = MinRotateBytes
	cfg.MaxFiles = 10
	cfg.RetainDays = 30
	cfg.SubjectSalt = []byte("instance-salt-1")
	cfg.Now = func() time.Time { return now }

	l, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	r1, err := l.Append(Entry{
		Direction:        DirectionInbound,
		Subject:          "inbound:ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789abcdefg",
		Method:           "node.status",
		RequestID:        testUUID,
		PolicyGeneration: 3,
		Stage:            StageComplete,
		DurationMS:       12,
		Bytes:            256,
		ResultCode:       "OK",
	})
	if err != nil {
		t.Fatal(err)
	}
	if r1.Seq != 1 || r1.PrevHash != GenesisHash {
		t.Fatalf("unexpected first record: %+v", r1)
	}

	// Cross UTC day boundary -> rotate to new file with continuous hash chain.
	now = now.Add(2 * time.Second)
	r2, err := l.Append(Entry{
		Direction:        DirectionLocal,
		Subject:          "local:uid-1000",
		Method:           "exec.run",
		RequestID:        testUUID,
		PolicyGeneration: 4,
		Stage:            StageDeny,
		DurationMS:       1,
		Bytes:            0,
		ResultCode:       "ERR_COMMAND_DENIED",
	})
	if err != nil {
		t.Fatal(err)
	}
	if r2.Seq != 2 || r2.PrevHash != r1.Hash {
		t.Fatalf("chain broken across UTC day rotation: %+v", r2)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen and continue appending seamlessly.
	l2, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	r3, err := l2.Append(Entry{
		Direction:        DirectionOutbound,
		Subject:          "local:uid-1000",
		Method:           "sync.manifest",
		RequestID:        "",
		PolicyGeneration: 4,
		Stage:            StageComplete,
		DurationMS:       5,
		Bytes:            1024,
		ResultCode:       "OK",
	})
	if err != nil {
		t.Fatal(err)
	}
	if r3.Seq != 3 || r3.PrevHash != r2.Hash {
		t.Fatalf("chain broken across reopen: %+v", r3)
	}
	if err := l2.Close(); err != nil {
		t.Fatal(err)
	}

	files, err := listAuditFiles(dir)
	if err != nil || len(files) != 2 {
		t.Fatalf("expected 2 files, got %d (%v)", len(files), err)
	}
	rep, err := VerifyChain(files)
	if err != nil {
		t.Fatalf("VerifyChain failed: %v", err)
	}
	if rep.Files != 2 || rep.Records != 3 || rep.FirstSeq != 1 || rep.LastSeq != 3 || rep.LastHash != r3.Hash {
		t.Fatalf("unexpected report: %+v", rep)
	}
}

func TestSizeRotationAndRetentionPruning(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	cfg := DefaultConfig(dir)
	cfg.RotateBytes = MinRotateBytes // 1 MiB
	cfg.MaxFiles = 2
	cfg.RetainDays = 5
	cfg.Now = func() time.Time { return now }

	l, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	// Write enough records to trigger size-based rotation past 1 MiB.
	var last Record
	// Prime a real segment with canonical records in one batch. Run the
	// threshold-crossing append through the production durability path.
	var fill bytes.Buffer
	for {
		r, line := l.record(Entry{Direction: DirectionLocal, Subject: "seed", Method: "node.status", Stage: StageComplete}, now)
		if fill.Len()+len(line) > int(cfg.RotateBytes) {
			break
		}
		fill.Write(line)
		l.seq, l.prevHash = r.Seq, r.Hash
	}
	if err := l.write(Record{Seq: l.seq, Hash: l.prevHash}, fill.Bytes()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		rec, err := l.Append(Entry{
			Direction:        DirectionLocal,
			Subject:          "local:bench",
			Method:           "node.status",
			RequestID:        testUUID,
			PolicyGeneration: 1,
			Stage:            StageComplete,
			DurationMS:       1,
			Bytes:            64,
			ResultCode:       "OK",
		})
		if err != nil {
			t.Fatal(err)
		}
		last = rec
	}

	files, err := listAuditFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("expected 2 files after 1 MiB rotation, got %d", len(files))
	}

	// Advance 10 days (> RetainDays=5) and write again -> triggers day rotation + prune + prune boundary record.
	now = now.AddDate(0, 0, 10)
	afterPrune, err := l.Append(Entry{
		Direction:        DirectionLocal,
		Subject:          "local:bench",
		Method:           "node.doctor",
		RequestID:        testUUID,
		PolicyGeneration: 2,
		Stage:            StageComplete,
		DurationMS:       3,
		Bytes:            128,
		ResultCode:       "OK",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Because both old files were >5 days old, pruning wrote a boundary record before afterPrune.
	if afterPrune.Seq != last.Seq+2 {
		t.Fatalf("expected prune boundary record + entry, got seq %d vs last %d", afterPrune.Seq, last.Seq)
	}

	filesAfter, err := listAuditFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(filesAfter) != 1 {
		t.Fatalf("expected old files pruned leaving 1 active file, got %d", len(filesAfter))
	}

	// Strict unpruned verification fails (starts at seq > 1), while pruned verification succeeds.
	if _, err := VerifyFiles(filesAfter, VerifyOptions{}); err == nil {
		t.Fatal("expected strict VerifyChain to reject pruned prefix")
	}
	rep, err := VerifyChain(filesAfter)
	if err != nil {
		t.Fatalf("VerifyDir(AllowPrunedPrefix) failed: %v", err)
	}
	if rep.PruneEvents != 1 || rep.Records != 2 {
		t.Fatalf("expected 1 prune boundary record and 2 total records, got %+v", rep)
	}

	// Ensure prune boundary summary contains NO file paths.
	raw, err := os.ReadFile(filesAfter[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), dir) || strings.Contains(string(raw), ".jsonl") {
		t.Fatal("prune boundary record leaked file path")
	}
}

func TestNoSecretLeakageAndControlRejection(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.SubjectSalt = []byte("secret-salt")
	l, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	fullFP := "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789abcdefg"
	secretURI := "octact://pair?v=1&ep=10.20.0.8:7680&fp=" + fullFP + "&tok=" + fullFP
	secretPath := `E:\Secret\keys\id_ed25519.key`
	secretCmd := "powershell -EncodedCommand SECRET_PAYLOAD"
	secretOSErr := "open E:\\Secret\\db.sqlite: Access is denied."

	// Valid record with full fingerprint as subject: subject MUST be anonymized!
	rec, err := l.Append(Entry{
		Direction:        DirectionInbound,
		Subject:          "inbound:" + fullFP,
		Method:           "node.status",
		RequestID:        testUUID,
		PolicyGeneration: 1,
		Stage:            StageComplete,
		DurationMS:       2,
		Bytes:            10,
		ResultCode:       "OK",
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rec.Subject, fullFP) || !validAnonSubject(rec.Subject) {
		t.Fatalf("subject not anonymized: %q", rec.Subject)
	}

	// Reject attempts to stuff URI, token, fingerprint, cmdline, body, path, PTY, OS error, or control chars.
	badEntries := []Entry{
		{Direction: DirectionLocal, Subject: "local:ok", Method: strings.Repeat("x", 43), Stage: StageAdmit},
		{Direction: DirectionLocal, Subject: "local:ok", Method: "secret.body", Stage: StageAdmit},
		{Direction: DirectionLocal, Subject: "local:ok", Method: "node.status", RequestID: "--password=123", Stage: StageAdmit},
		{Direction: DirectionLocal, Subject: "local:a\nb", Method: "node.status", Stage: StageAdmit},
		{Direction: DirectionLocal, Subject: "local:a\x00b", Method: "node.status", Stage: StageAdmit},
		{Direction: DirectionLocal, Subject: "local:a\x1bb", Method: "node.status", Stage: StageAdmit},
		{Direction: DirectionLocal, Subject: "local:a\uFFFD", Method: "node.status", Stage: StageAdmit},
		{Direction: DirectionLocal, Subject: "local:ok", Method: secretURI, Stage: StageAdmit},
		{Direction: DirectionLocal, Subject: "local:ok", Method: secretCmd, Stage: StageAdmit},
		{Direction: DirectionLocal, Subject: "local:ok", Method: secretPath, Stage: StageAdmit},
		{Direction: DirectionLocal, Subject: "local:ok", Method: "node.status", RequestID: fullFP, Stage: StageAdmit},
		{Direction: DirectionLocal, Subject: "local:ok", Method: "node.status", RequestID: secretURI, Stage: StageAdmit},
		{Direction: DirectionLocal, Subject: "local:ok", Method: "node.status", RequestID: "prune-f1-s10", Stage: StageAdmit},
		{Direction: DirectionLocal, Subject: "local:ok", Method: "node.status", Stage: Stage("screen:password123")},
		{Direction: DirectionLocal, Subject: "local:ok", Method: "node.status", Stage: StagePrune},
		{Direction: DirectionLocal, Subject: "local:ok", Method: "node.status", Stage: StageDeny, ResultCode: secretOSErr},
		{Direction: DirectionLocal, Subject: "local:ok", Method: "node.status", Stage: StageDeny, ResultCode: "PTY output: hunter2"},
		{Direction: DirectionLocal, Subject: "local:ok", Method: "node.status", Stage: StageComplete, DurationMS: -1},
		{Direction: DirectionLocal, Subject: "local:ok", Method: "node.status", Stage: StageComplete, Bytes: -5},
	}
	for i, bad := range badEntries {
		if _, err := l.Append(bad); err == nil {
			t.Errorf("case %d: accepted disallowed audit entry: %+v", i, bad)
		}
	}

	files, err := listAuditFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, secret := range []string{fullFP, secretURI, secretPath, secretCmd, secretOSErr, "hunter2", "password123"} {
		if strings.Contains(text, secret) {
			t.Fatalf("audit log leaked sensitive string %q", secret)
		}
	}

	// Verify exact whitelist keys only.
	var obj map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(raw), &obj); err != nil {
		t.Fatal(err)
	}
	if len(obj) != len(allowedKeys) {
		t.Fatalf("unexpected field count %d", len(obj))
	}
	for k := range obj {
		if _, ok := allowedKeys[k]; !ok {
			t.Fatalf("non-whitelisted field %q", k)
		}
	}
}

func TestTamperDeletionAndTruncationDetection(t *testing.T) {
	makeLog := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		l, err := Open(DefaultConfig(dir))
		if err != nil {
			t.Fatal(err)
		}
		for range 3 {
			if _, err := l.Append(Entry{
				Direction:        DirectionLocal,
				Subject:          "local:admin",
				Method:           "node.status",
				RequestID:        testUUID,
				PolicyGeneration: 1,
				Stage:            StageComplete,
				ResultCode:       "OK",
			}); err != nil {
				t.Fatal(err)
			}
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		files, _ := listAuditFiles(dir)
		return files[0]
	}

	t.Run("delete_whole_tail", func(t *testing.T) {
		p := makeLog(t)
		b, _ := os.ReadFile(p)
		if err := os.WriteFile(p, b[:bytes.LastIndexByte(b[:len(b)-1], 10)+1], 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyChain([]string{p}); err == nil {
			t.Fatal("lost tail accepted")
		}
	})
	t.Run("tamper_field", func(t *testing.T) {
		p := makeLog(t)
		raw, _ := os.ReadFile(p)
		tampered := bytes.Replace(raw, []byte(`"OK"`), []byte(`"ERR_IO"`), 1)
		_ = os.WriteFile(p, tampered, 0o600)
		if _, err := VerifyChain([]string{p}); err == nil {
			t.Fatal("failed to detect field tamper")
		}
	})

	t.Run("delete_middle_line", func(t *testing.T) {
		p := makeLog(t)
		raw, _ := os.ReadFile(p)
		lines := bytes.Split(bytes.TrimSuffix(raw, []byte{'\n'}), []byte{'\n'})
		broken := bytes.Join([][]byte{lines[0], lines[2]}, []byte{'\n'})
		broken = append(broken, '\n')
		_ = os.WriteFile(p, broken, 0o600)
		if _, err := VerifyChain([]string{p}); err == nil {
			t.Fatal("failed to detect deleted line")
		}
	})

	t.Run("truncate_trailing_newline", func(t *testing.T) {
		p := makeLog(t)
		raw, _ := os.ReadFile(p)
		_ = os.WriteFile(p, raw[:len(raw)-5], 0o600)
		if _, err := VerifyChain([]string{p}); err == nil {
			t.Fatal("failed to detect truncation")
		}
	})

	t.Run("extra_field", func(t *testing.T) {
		p := makeLog(t)
		raw, _ := os.ReadFile(p)
		extra := bytes.Replace(raw, []byte(`"result_code":"OK"`), []byte(`"result_code":"OK","secret":"x"`), 1)
		_ = os.WriteFile(p, extra, 0o600)
		if _, err := VerifyChain([]string{p}); err == nil {
			t.Fatal("failed to detect extra field")
		}
	})

	t.Run("corrupt_blocks_reopen", func(t *testing.T) {
		p := makeLog(t)
		raw, _ := os.ReadFile(p)
		_ = os.WriteFile(p, raw[:len(raw)-3], 0o600)
		if l, err := Open(DefaultConfig(filepath.Dir(p))); err != ErrAudit || l != nil {
			t.Fatalf("expected ERR_AUDIT on corrupt reopen, got %v", err)
		}
	})
}

func TestFailureTriggersLatchAndPauseNeverBlocked(t *testing.T) {
	dir := t.TempDir()
	var ff *faultFile
	var failCalls atomic.Int32
	var logger *Logger

	cfg := DefaultConfig(dir)
	cfg.openFile = func(name string, flag int, perm os.FileMode) (writeSyncCloser, error) {
		f, err := os.OpenFile(name, flag, perm)
		if err != nil {
			return nil, err
		}
		ff = &faultFile{File: f}
		return ff, nil
	}
	cfg.OnFailure = func(err error) {
		failCalls.Add(1)
		// Prove calling RecordPauseBestEffort from OnFailure does NOT deadlock!
		_ = logger.RecordPauseBestEffort(9, protocol.Code("ERR_AUDIT"))
	}

	var err error
	logger, err = Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	if err := logger.CheckWritable(); err != nil {
		t.Fatal(err)
	}

	ff.failSync.Store(true)
	if _, err := logger.Append(Entry{
		Direction:        DirectionLocal,
		Subject:          "local:user",
		Method:           "exec.run",
		RequestID:        testUUID,
		PolicyGeneration: 1,
		Stage:            StageAdmit,
		ResultCode:       "OK",
	}); err != ErrAudit {
		t.Fatalf("expected ERR_AUDIT on sync failure, got %v", err)
	}
	if failCalls.Load() != 1 {
		t.Fatalf("expected OnFailure once, got %d", failCalls.Load())
	}
	if err := logger.CheckWritable(); err != ErrAudit {
		t.Fatalf("expected CheckWritable ERR_AUDIT after failure, got %v", err)
	}
	// Emergency stop best-effort must return promptly without blocking or invoking OnFailure again.
	if err := logger.RecordPauseBestEffort(9, protocol.Code("ERR_REMOTE_PAUSED")); err != ErrAudit {
		t.Fatalf("expected ERR_AUDIT diagnostic from broken logger, got %v", err)
	}
	if failCalls.Load() != 1 {
		t.Fatalf("best-effort pause must not recurse OnFailure, got %d", failCalls.Load())
	}
}

func TestConcurrentAppend(t *testing.T) {
	dir := t.TempDir()
	l, err := Open(DefaultConfig(dir))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := range 16 {
		wg.Go(func() {
			for range 3 {
				if _, err := l.Append(Entry{
					Direction:        DirectionLocal,
					Subject:          "local:worker",
					Method:           "node.status",
					RequestID:        testUUID,
					PolicyGeneration: uint64(g + 1),
					Stage:            StageComplete,
					ResultCode:       "OK",
				}); err != nil {
					t.Errorf("append failed: %v", err)
				}
			}
		})
	}
	wg.Wait()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	rep, err := VerifyDir(dir, VerifyOptions{})
	if err != nil {
		t.Fatalf("VerifyDir failed: %v", err)
	}
	if rep.Records != 48 || rep.LastSeq != 48 {
		t.Fatalf("expected 400 records, got %+v", rep)
	}
}

var allowedKeys = map[string]struct{}{"ts": {}, "seq": {}, "direction": {}, "subject": {}, "method": {}, "request_id": {}, "policy_generation": {}, "stage": {}, "duration_ms": {}, "bytes": {}, "result_code": {}, "prev_hash": {}, "hash": {}}

func TestCountPruneAndLostPrefix(t *testing.T) {
	dir := t.TempDir()
	c := DefaultConfig(dir)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	c.Now = func() time.Time { return now }
	c.MaxFiles = 2
	e := Entry{Direction: DirectionLocal, Subject: "admin", Method: "node.status", Stage: StageAdmit}
	for range 5 {
		l, err := Open(c)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = l.Append(e); err != nil {
			t.Fatal(err)
		}
		if err = l.Close(); err != nil {
			t.Fatal(err)
		}
		now = now.Add(24 * time.Hour)
	}
	paths, err := listAuditFiles(dir)
	if err != nil || len(paths) != 2 {
		t.Fatal(err)
	}
	if _, err := VerifyChain(paths); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyChain(paths[1:]); err == nil {
		t.Fatal("missing segment")
	}
}

func TestBestEffortAndWriteFailure(t *testing.T) {
	c := DefaultConfig(t.TempDir())
	var calls atomic.Int32
	c.OnFailure = func(error) { calls.Add(1) }
	var file *faultFile
	c.openFile = func(path string, flags int, mode os.FileMode) (writeSyncCloser, error) {
		f, err := os.OpenFile(path, flags, mode)
		file = &faultFile{File: f}
		return file, err
	}
	l, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.mu.Lock()
	file.failWrite.Store(true)
	if err := l.RecordPauseBestEffort(1, ""); err != nil {
		l.mu.Unlock()
		t.Fatal(err)
	}
	l.mu.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for l.pending.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if calls.Load() != 1 || l.CheckWritable() != ErrAudit {
		t.Fatal("write failure not fenced")
	}
}
