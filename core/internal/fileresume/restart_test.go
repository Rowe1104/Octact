package fileresume

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func directory(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	return dir
}

func request(dir string) Request {
	return Request{ID: [16]byte{1}, Peer: [32]byte{2}, Generation: 3, Replace: true,
		Source: filepath.Join(dir, "源文件 #1 & Ω"), Target: filepath.Join(dir, "目标 ✨")}
}

func checkStatus(t *testing.T, r Request, want Phase) Status {
	t.Helper()
	s, err := r.Query(t.Context())
	must(t, err)
	if s.Phase != want {
		t.Fatalf("phase %q, want %q", s.Phase, want)
	}
	return s
}

func checkFile(t *testing.T, path, expect string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	must(t, err)
	if string(raw) != expect {
		t.Fatalf("unexpected contents at %s", path)
	}
}

// Re-enter the test binary in the synthetic directory. Exit without handing
// any handles or session objects back to the parent.
func TestInterruptedWorker(t *testing.T) {
	raw := os.Getenv("OCTACT_TEST_INTERRUPT")
	if raw == "" {
		t.Skip("subprocess only")
	}
	dir, err := os.Getwd()
	must(t, err)
	r := request(dir)
	if raw == "commit" {
		must(t, r.Commit(t.Context()))
		os.Exit(23) // Receipt is durable but the caller gets no reply.
	}
	blocks, err := strconv.ParseInt(raw, 10, 64)
	must(t, err)
	started := time.Now()
	must(t, r.Start(t.Context()))
	t.Logf("plan=%s", time.Since(started))
	started = time.Now()
	n, err := r.Copy(t.Context(), blocks)
	must(t, err)
	if n != blocks*blockSize {
		t.Fatalf("checkpointed %d", n)
	}
	t.Logf("before exit copied=%d time=%s", n, time.Since(started))
	os.Exit(23)
}

func interrupt(t *testing.T, dir, step string) {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestInterruptedWorker$", "-test.v")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "OCTACT_TEST_INTERRUPT="+step)
	output, err := cmd.CombinedOutput()
	t.Logf("interrupted process: %s", output)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 23 {
		t.Fatalf("child exit: %v", err)
	}
}

func TestRestart(t *testing.T) { restart(t, 3*blockSize+1, 2) }

// OCTACT_TEST_LARGE_FILE=1 go test -count=1 -run '^TestLargeRestart$' -v .
// Requires at least 17 GiB available in the test temporary directory.
func TestLargeRestart(t *testing.T) {
	if os.Getenv("OCTACT_TEST_LARGE_FILE") != "1" {
		t.Skip("opt in for two real 8 GiB + 1 B files")
	}
	restart(t, 8<<30+1, 4096)
}

func restart(t *testing.T, size, blocks int64) {
	dir := directory(t)
	r := request(dir)
	ctx := t.Context()
	started := time.Now()
	f, err := os.Create(r.Source)
	must(t, err)
	h := sha256.New()
	random := rand.NewChaCha8([32]byte{42})
	n, err := io.CopyN(io.MultiWriter(f, h), random, size)
	must(t, err)
	must(t, f.Sync())
	must(t, f.Close())
	if n != size {
		t.Fatalf("generated %d", n)
	}
	t.Logf("generated=%d sha256=%x time=%s", n, h.Sum(nil), time.Since(started))
	must(t, os.WriteFile(r.Target, []byte("original"), 0600))
	interrupt(t, dir, strconv.FormatInt(blocks, 10))
	checkFile(t, r.Target, "original")
	started = time.Now()
	s := checkStatus(t, r, Receiving)
	if s.FirstMissing != blocks*blockSize || s.MissingBytes != size-blocks*blockSize {
		t.Fatalf("missing: %+v", s)
	}
	t.Logf("query reused=%d missing=%d time=%s", s.FirstMissing, s.MissingBytes, time.Since(started))

	// Version drift must stop the task before writing another block.
	info, err := os.Stat(r.Source)
	must(t, err)
	must(t, os.Chtimes(r.Source, info.ModTime(), info.ModTime().Add(time.Minute)))
	n, err = r.Copy(ctx, 1)
	if !errors.Is(err, ErrSource) || n != 0 {
		t.Fatalf("changed source: %d %v", n, err)
	}
	t.Logf("changed version rejected: %v copied=%d", err, n)
	// Same length and original timestamp. The first missing block has to
	// match its planned digest before it can be written.
	flip := func() {
		f, err := os.OpenFile(r.Source, os.O_RDWR, 0)
		must(t, err)
		var b [1]byte
		_, err = f.ReadAt(b[:], s.FirstMissing)
		must(t, err)
		b[0] ^= 1
		_, err = f.WriteAt(b[:], s.FirstMissing)
		must(t, err)
		must(t, f.Close())
		must(t, os.Chtimes(r.Source, info.ModTime(), info.ModTime()))
	}
	flip()
	n, err = r.Copy(ctx, 1)
	if !errors.Is(err, ErrSource) || n != 0 {
		t.Fatalf("changed block: %d %v", n, err)
	}
	t.Logf("changed content rejected at offset=%d copied=%d", s.FirstMissing, n)
	checkFile(t, r.Target, "original")
	flip()
	started = time.Now()
	n, err = r.Copy(ctx, math.MaxInt64)
	must(t, err)
	if n != s.MissingBytes {
		t.Fatalf("resent confirmed blocks: %d", n)
	}
	t.Logf("resumed copied=%d time=%s", n, time.Since(started))
	started = time.Now()
	interrupt(t, dir, "commit")
	t.Logf("commit=%s", time.Since(started))
	must(t, os.Remove(r.Source))
	s = checkStatus(t, r, Committed)
	if !errors.Is(r.Commit(ctx), ErrState) {
		t.Fatal("replayed commit")
	}
	started = time.Now()
	dest, err := os.Open(r.Target)
	must(t, err)
	got := sha256.New()
	n, err = io.Copy(got, dest)
	must(t, err)
	must(t, dest.Close())
	if n != size || s.Size != size || !bytes.Equal(got.Sum(nil), h.Sum(nil)) || !bytes.Equal(s.SHA256[:], h.Sum(nil)) {
		t.Fatal("digest or size mismatch")
	}
	t.Logf("lost response queried=%s replay refused, verified=%d sha256=%x time=%s", s.Phase, n, got.Sum(nil), time.Since(started))
	must(t, os.Remove(r.Target))
	entries, err := os.ReadDir(dir)
	must(t, err)
	if len(entries) != 1 {
		t.Fatalf("unexpected leftovers: %v", entries)
	}
	state, err := os.ReadDir(filepath.Join(dir, entries[0].Name()))
	must(t, err)
	if len(state) != 1 || state[0].Name() != "state" {
		t.Fatalf("unexpected task files: %v", state)
	}
	t.Log("source and destination removed, only receipt remains until test cleanup")
}
