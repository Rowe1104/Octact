//go:build octact_native

package fileresume

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// A PlanStore owns an isolated, trusted local directory on a hard-link
// capable filesystem. Use one root per endpoint and keep the private subtree
// intact across restarts. Do not allow outside writers or path redirection.
type PlanStore struct {
	Root string
	// Set only for a colocated sender. Never derive this from an offer.
	LocalSourceRoot string
}

// Binding must be supplied by the authenticated session on every call.
// Sender and Receiver are ordered certificate fingerprints, even for pulls.
type Binding struct {
	Sender, Receiver [32]byte
	Generation       uint64
	Pull             bool
}

type Files struct {
	Source, Target string // portable slash paths relative to the respective endpoint roots
	Replace        bool
}

const (
	Planned     Phase = "planned"
	Opened      Phase = "opened"
	planDir           = privatePrefix + "sync2"
	recordLimit       = 64 << 10
)

type PlanStatus struct {
	Phase    Phase
	Offer    Offer
	Prehash  time.Duration // sender's first pass, excluding sync and revalidation
	Previous *FileVersion  // nil on the receiver means the target must remain absent
}

// ErrNoPlan distinguishes an absent publication from a missing file in an
// existing task. Neither error grants permission to replay a side effect.
var ErrNoPlan = errors.New("sync-2 task not found")

type record struct {
	PlanStatus
	Dir string
}

func (b Binding) valid() bool {
	return b.Sender != [32]byte{} && b.Receiver != [32]byte{} && b.Sender != b.Receiver && b.Generation != 0
}

func nameOK(s string) bool {
	if s == "" || len(s) > 4096 || !utf8.ValidString(s) || strings.ContainsRune(s, utf8.RuneError) ||
		strings.ContainsAny(s, "\\:\x00") {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || part == "." || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") ||
			!filepath.IsLocal(part) || strings.HasPrefix(strings.ToLower(part), privatePrefix) {
			return false
		}
	}
	return true
}

func (o Offer) valid() bool {
	v := o.Version
	if !o.Binding.valid() || o.ID == [16]byte{} || !nameOK(o.Source) || !nameOK(o.Target) ||
		v.Size < 0 || v.Modified.IsZero() || v.Modified.Location() != time.UTC ||
		v.SHA256 == [32]byte{} || o.Manifest == [32]byte{} {
		return false
	}
	if v.Size == 0 {
		return v.SHA256 == sha256.Sum256(nil) && o.Manifest == v.SHA256
	}
	return o.Blocks() != 1 || o.Manifest == sha256.Sum256(v.SHA256[:])
}

func (s PlanStore) root(create bool) (*os.Root, error) {
	if !filepath.IsAbs(s.Root) || filepath.Clean(s.Root) != s.Root {
		return nil, ErrBinding
	}
	if err := plain(filepath.Join(s.Root, "probe")); err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(s.Root)
	if err != nil {
		return nil, err
	}
	if err := checkRoot(r); err != nil {
		r.Close()
		return nil, err
	}
	if create {
		if err := r.Mkdir(planDir, 0700); err != nil && !os.IsExist(err) {
			r.Close()
			return nil, err
		}
	}
	st, err := r.Lstat(planDir)
	if !create && os.IsNotExist(err) {
		r.Close()
		return nil, ErrNoPlan
	}
	if err != nil || !st.IsDir() {
		r.Close()
		return nil, errors.Join(ErrIntegrity, err)
	}
	return r, nil
}

func checkRoot(root *os.Root) error {
	current, err := os.Lstat(root.Name())
	pinned, statErr := root.Stat(".")
	if err != nil || statErr != nil || !os.SameFile(current, pinned) {
		return errors.Join(ErrBinding, err, statErr)
	}
	return nil
}

func (r record) pages(root *os.Root) (*os.File, error) {
	t := task{root: root, dir: filepath.Join(planDir, r.Dir)}
	f, err := t.file(t.path("pages"), os.O_RDONLY)
	if err != nil {
		return nil, errors.Join(ErrIntegrity, err)
	}
	st, err := f.Stat()
	if err != nil || st.Size() != (r.Offer.Blocks()+r.Offer.Pages())*sha256.Size {
		f.Close()
		return nil, errors.Join(ErrIntegrity, err)
	}
	return f, nil
}

func slot(n int64) string { return filepath.Join(planDir, fmt.Sprintf("slot-%d", n)) }

func loadRecord(root *os.Root, n int64) (record, error) {
	var r record
	f, err := (&task{root: root}).file(slot(n), os.O_RDONLY)
	if err != nil {
		return r, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, recordLimit))
	if err != nil {
		return r, err
	}
	if len(data) <= sha256.Size || len(data) == recordLimit {
		return r, ErrIntegrity
	}
	raw := data[:len(data)-sha256.Size]
	if sha256.Sum256(raw) != [32]byte(data[len(raw):]) || json.Unmarshal(raw, &r) != nil ||
		!r.Offer.valid() || (r.Phase != Planned && r.Phase != Opened) ||
		!strings.HasPrefix(r.Dir, "task-") || !nameOK(r.Dir) || strings.Contains(r.Dir, "/") {
		return record{}, ErrIntegrity
	}
	st, err := root.Lstat(filepath.Join(planDir, r.Dir))
	if err != nil || !st.IsDir() {
		return record{}, errors.Join(ErrIntegrity, err)
	}
	// A copied slot may have a valid checksum but no longer be linked to
	// its task. Never resume from a detached journal entry.
	peer, err := root.Lstat(filepath.Join(planDir, r.Dir, "record"))
	st, statErr := f.Stat()
	if err != nil || statErr != nil || !os.SameFile(peer, st) {
		return record{}, errors.Join(ErrIntegrity, err, statErr)
	}
	return r, nil
}

// A complete record is linked into the next free slot only after all files
// are synced and closed. Link is a no-replace compare-and-insert across
// processes. Losers inspect the new slot before trying the next. No global
// mutex or long-running hash under a lock, and no stale lock after exit.
func (r record) publish(ctx context.Context, t *staging) (record, error) {
	data, err := json.Marshal(r)
	if err != nil {
		return record{}, err
	}
	if len(data)+sha256.Size >= recordLimit {
		return record{}, ErrBinding
	}
	sum := sha256.Sum256(data)
	f, err := t.newFile("record")
	if err != nil {
		return record{}, err
	}
	_, err = f.Write(append(data, sum[:]...))
	if err = finish(f, err); err != nil {
		return record{}, err
	}
	if err := t.check(); err != nil {
		return record{}, err
	}
	return scanRecords(ctx, t.root, r.Offer.Binding, r.Offer.ID, &r)
}

func finish(f *os.File, err error) error {
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func scanRecords(ctx context.Context, root *os.Root, b Binding, id [16]byte, add *record) (record, error) {
	for i := int64(0); ; i++ {
		if err := ctx.Err(); err != nil {
			return record{}, err
		}
		other, err := loadRecord(root, i)
		if os.IsNotExist(err) {
			// Never fill a hole in the published journal. A concurrent
			// append can also move the tail while it is being inspected.
			later, err := hasSlotFrom(ctx, root, i)
			if err != nil {
				return record{}, err
			}
			if later {
				if _, current := root.Lstat(slot(i)); current != nil {
					return record{}, errors.Join(ErrIntegrity, current)
				}
				i--
				continue
			}
			// A candidate without a staging directory is Open's preflight.
			if add == nil || add.Dir == "" {
				return record{}, ErrNoPlan
			}
			if err := ctx.Err(); err != nil {
				return record{}, err
			}
			if err := checkRoot(root); err != nil {
				return record{}, err
			}
			err = root.Link(filepath.Join(planDir, add.Dir, "record"), slot(i))
			if err == nil {
				return *add, nil
			}
			if os.IsExist(err) {
				i--
				continue
			}
			return record{}, err
		}
		if err != nil {
			return record{}, err
		}
		if other.Offer.ID == id {
			if other.Offer.Binding != b || add != nil && (other.Offer != add.Offer || other.Phase != add.Phase) {
				return record{}, ErrBinding
			}
			return other, nil
		}
		if add != nil && add.Phase == Opened && other.Phase == Opened {
			if err := other.distinct(root, *add); err != nil {
				return record{}, err
			}
		}
	}
}

// Checking only the next slot misses two or more consecutive holes. Scan
// in fixed batches at the apparent tail, allowing for concurrent appends.
func hasSlotFrom(ctx context.Context, root *os.Root, first int64) (bool, error) {
	dir, err := root.Open(planDir)
	if err != nil {
		return false, err
	}
	defer dir.Close()
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		names, err := dir.Readdirnames(64)
		for _, name := range names {
			if suffix, ok := strings.CutPrefix(name, "slot-"); ok {
				n, parseErr := strconv.ParseInt(suffix, 10, 64)
				if parseErr != nil || n < 0 || strconv.FormatInt(n, 10) != suffix {
					return false, ErrIntegrity
				}
				if n >= first {
					return true, nil
				}
			}
		}
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
}

func (r record) distinct(root *os.Root, other record) error {
	// Conservatively reject case and canonical Unicode aliases even on
	// case-sensitive volumes, plus any two names for the same existing file.
	if strings.EqualFold(norm.NFC.String(r.Offer.Target), norm.NFC.String(other.Offer.Target)) {
		return ErrBusy
	}
	if r.Previous == nil || other.Previous == nil {
		return nil
	}
	a, err := root.Lstat(filepath.Join(planDir, r.Dir, "previous"))
	if err != nil {
		return err
	}
	b, err := root.Lstat(filepath.Join(planDir, other.Dir, "previous"))
	if err != nil {
		return err
	}
	if os.SameFile(a, b) {
		return ErrBusy
	}
	return nil
}
