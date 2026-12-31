// Package fileresume experiments with process-crash recovery of a single local
// file. The caller supplies authenticated bindings and a trusted destination
// directory with a single owning process and hard-link support. The owner
// must protect the private task directory and exclude external writes during
// replacement. No transport, directory fsync or power-loss guarantee.
package fileresume

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	ErrBinding   = errors.New("resume request does not match task")
	ErrSource    = errors.New("source changed")
	ErrTarget    = errors.New("target conflict")
	ErrIntegrity = errors.New("invalid resume data")
	ErrUnknown   = errors.New("commit outcome unknown")
	ErrState     = errors.New("operation disallowed in current state")
	ErrBusy      = errors.New("task in use")
)

// A Request is keyed by destination directory and caller-persisted random ID.
// Supply the current authenticated peer fingerprint and grant generation on
// every operation. Source and Target must be canonical absolute file paths.
type Request struct {
	ID             [16]byte
	Peer           [32]byte
	Generation     uint64
	Pull, Replace  bool
	Source, Target string
}

type Phase string

const (
	Receiving Phase = "receiving"
	intent    Phase = "intent"
	Committed Phase = "committed"
	Cancelled Phase = "cancelled"
)

type Status struct {
	Phase        Phase
	Size         int64
	SHA256       [32]byte
	MissingBytes int64
	FirstMissing int64 // byte offset, -1 when none
}

type version struct {
	Size     int64
	Modified time.Time
	SHA256   [32]byte
}

type checkpoint struct {
	Binding, Manifest [32]byte
	Source            version
	Previous          *version
	Staged            time.Time // version of the pinned file at commit intent
	Confirmed         int64     // contiguous byte frontier, always revalidated on disk
	Phase             Phase
}

type task struct {
	req         Request
	root        *os.Root
	dir, target string
	checkpoint
}

var active sync.Map

const privatePrefix = ".octact-resume-"

func plain(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !utf8.ValidString(path) ||
		strings.ContainsRune(path, utf8.RuneError) || !filepath.IsLocal(filepath.Base(path)) ||
		strings.ContainsAny(strings.TrimPrefix(path, filepath.VolumeName(path)), ":\x00") {
		return ErrBinding
	}
	// Reserve the whole task subtree, including a nested target such as
	// another transfer's data, pin or checkpoint.
	for part := path; ; part = filepath.Dir(part) {
		if strings.HasPrefix(strings.ToLower(filepath.Base(part)), privatePrefix) {
			return ErrBinding
		}
		dir := filepath.Dir(part)
		if dir == part {
			return nil
		}
		st, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if !st.IsDir() {
			return ErrBinding
		}
	}
}

func (r Request) run(ctx context.Context, create bool, fn func(*task) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.ID == [16]byte{} || r.Peer == [32]byte{} || r.Generation == 0 || r.Source == r.Target {
		return ErrBinding
	}
	if err := plain(r.Target); err != nil {
		return err
	}
	if _, busy := active.LoadOrStore(r.ID, true); busy {
		return ErrBusy
	}
	defer active.Delete(r.ID)
	root, err := os.OpenRoot(filepath.Dir(r.Target))
	if err != nil {
		return err
	}
	defer root.Close()
	t := &task{req: r, root: root, dir: fmt.Sprintf("%s%x", privatePrefix, r.ID), target: filepath.Base(r.Target)}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	binding := sha256.Sum256(raw)
	if create {
		if err := root.Mkdir(t.dir, 0700); err != nil {
			return err
		}
		t.Binding = binding
		t.Phase = Receiving
		if err := fn(t); err != nil {
			// Nothing was published. Remove only the files created by this attempt.
			return errors.Join(err, t.cleanup(), root.Remove(t.dir))
		}
		return nil
	}
	st, err := root.Lstat(t.dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return ErrIntegrity
	}
	if err := t.load(); err != nil {
		return err
	}
	if t.Binding != binding {
		return ErrBinding
	}
	return fn(t)
}

func (t *task) path(name string) string { return filepath.Join(t.dir, name) }

func (t *task) file(name string, flags int) (*os.File, error) {
	info, err := t.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrIntegrity
	}
	f, err := t.root.OpenFile(name, flags, 0)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !os.SameFile(st, info) {
		f.Close()
		return nil, errors.Join(ErrIntegrity, err)
	}
	return f, nil
}

func (t *task) newFile(name string) (*os.File, error) {
	return t.root.OpenFile(t.path(name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
}

// Replace a bounded, checksummed snapshot only after syncing its contents.
// A missing or invalid snapshot fails closed. A stray temporary file is
// never read as an acknowledgement.
func (t *task) save() error {
	data, err := json.Marshal(t.checkpoint)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	name := "pending-" + rand.Text()
	f, err := t.newFile(name)
	if err != nil {
		return err
	}
	if _, err = f.Write(append(data, sum[:]...)); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = t.root.Rename(t.path(name), t.path("state"))
	}
	if err != nil {
		return errors.Join(err, t.root.Remove(t.path(name)))
	}
	return nil
}

func (t *task) load() error {
	f, err := t.file(t.path("state"), os.O_RDONLY)
	if err != nil {
		return err
	}
	defer f.Close()
	const limit = 4096
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return err
	}
	if len(data) <= sha256.Size || len(data) == limit {
		return ErrIntegrity
	}
	raw := data[:len(data)-sha256.Size]
	sum := sha256.Sum256(raw)
	if !bytes.Equal(sum[:], data[len(raw):]) || json.Unmarshal(raw, &t.checkpoint) != nil ||
		t.Source.Size < 0 || t.Confirmed < 0 || t.Confirmed > t.Source.Size ||
		(t.Confirmed != t.Source.Size && t.Confirmed%blockSize != 0) {
		return ErrIntegrity
	}
	switch t.Phase {
	case Receiving, intent, Committed, Cancelled:
		return nil
	}
	return ErrIntegrity
}

func (t *task) cleanup() error {
	var err error
	for _, name := range []string{"data", "pin", "previous", "manifest"} {
		if e := t.root.Remove(t.path(name)); e != nil && !os.IsNotExist(e) {
			err = errors.Join(err, e)
		}
	}
	return err
}

// Cancel discards the payload but keeps a tombstone. Context cancellation
// alone only pauses copying. Never discard evidence of an uncertain commit.
func (r Request) Cancel(ctx context.Context) error {
	return r.run(ctx, false, func(t *task) error {
		switch t.Phase {
		case Receiving:
			t.Phase = Cancelled
			if err := t.save(); err != nil {
				return err
			}
		case Cancelled:
		default:
			return ErrState
		}
		return t.cleanup()
	})
}
