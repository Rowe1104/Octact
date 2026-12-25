package requests

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise real snapshots with a test lock. Crash-released native lock
// semantics are tested separately in each platform adapter.
type testFS struct{ fail bool }
type lease struct{ *os.File }

func (l lease) Close() error {
	if err := l.File.Close(); err != nil {
		return err
	}
	return os.Remove(l.Name())
}
func (*testFS) Lock(path string) (io.Closer, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	return lease{f}, nil
}
func (fs *testFS) Replace(tmp, dst string) error {
	if fs.fail {
		return errors.New("disk full")
	}
	return os.Rename(tmp, dst)
}

func TestFileRecoveryExpiryAndConcurrency(t *testing.T) {
	path := filepath.Join(t.TempDir(), "状态 😀")
	at := time.Now()
	now := func() time.Time { return at }
	fs := &testFS{}
	key := bytes.Repeat([]byte{1}, 32)
	var db *FileStore
	f := &fixture{}
	open := func(create bool) {
		var err error
		db, err = OpenFileStore(fs, path, key, now, create)
		if err != nil {
			t.Fatal(err)
		}
		f.Ledger, err = Open(t.Context(), db, now, func(context.Context, Subject, string, string) error { return nil }, make([]byte, 32))
		if err != nil {
			t.Fatal(err)
		}
	}
	open(true)
	if _, err := OpenFileStore(fs, path, key, now, false); err != unavailable {
		t.Fatal("double owner", err)
	}
	var claims atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			ticket, _, err := f.Begin(t.Context(), alice, []byte(write))
			if ticket != nil && err == nil {
				claims.Add(1)
			} else if err != busy {
				t.Errorf("unexpected claim %v", err)
			}
		})
	}
	wg.Wait()
	if claims.Load() != 1 {
		t.Fatal("multiple claims")
	}
	// Release the lock without finalizing the request.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	open(false)
	f.status(t, alice, "indeterminate")
	at = at.Add(retention)
	f.status(t, alice, "unknown")
	ticket := f.begin(t, write, nil)
	if err := ticket.Finish(t.Context(), []byte(success)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte("private")) || bytes.Contains(raw, []byte(uuid)) {
		t.Fatal("plaintext", err)
	}
	open(false)
	f.status(t, alice, "succeeded")
	at = at.Add(retention)
	if err := db.Update(t.Context(), func(map[Key]Record) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if rows, err := db.load(); err != nil || len(rows) != 0 {
		t.Fatal("expired row persisted", err)
	}
	db.Close()
}

func TestFileRollbackTamperAndMissingKey(t *testing.T) {
	fs := &testFS{}
	dir := t.TempDir()
	path := filepath.Join(dir, "requests")
	key := bytes.Repeat([]byte{2}, 32)
	open := func(k []byte, create bool) (*FileStore, error) { return OpenFileStore(fs, path, k, time.Now, create) }
	if _, err := open(nil, true); err != unavailable {
		t.Fatal("missing key")
	}
	if _, err := open(key, false); err != ioFailure {
		t.Fatal("missing store")
	}
	db, err := open(key, true)
	if err != nil {
		t.Fatal(err)
	}
	edit := func(rows map[Key]Record) error { rows[Key{RequestID: uuid}] = Record{State: "running"}; return nil }
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Update(t.Context(), func(m map[Key]Record) error { edit(m); return busy }); err != busy {
		t.Fatal("callback")
	}
	fs.fail = true
	if db.Update(t.Context(), edit) != ioFailure {
		t.Fatal("publish failure")
	}
	fs.fail = false
	if db.Update(t.Context(), edit) != ioFailure {
		t.Fatal("not fenced")
	}
	db.Close()
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, original) {
		t.Fatal("rollback", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("left temporary files")
	}
	if _, err = open(make([]byte, 32), false); err != ioFailure {
		t.Fatal("wrong key", err)
	}
	if _, err = open(key, true); err != ioFailure {
		t.Fatal("reinitialization")
	}
	db, err = open(key, false)
	if err != nil || db.Update(t.Context(), edit) != nil {
		t.Fatal(err)
	}
	defer db.Close()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw[24] ^= 1
	if os.WriteFile(path, raw, 0600) != nil {
		t.Fatal("corrupt")
	}
	if db.Update(t.Context(), edit) != ioFailure {
		t.Fatal("tampering")
	}
	db.Close()
	for _, b := range [][]byte{raw, original[:len(original)-1], append(original, 0), nil} {
		if os.WriteFile(path, b, 0600) != nil {
			t.Fatal("inject")
		}
		if _, err = open(key, false); err != ioFailure {
			t.Fatal("corruption accepted", err)
		}
	}
}
