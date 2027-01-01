//go:build octact_native

package fileresume

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
)

const (
	Prepared   Phase = "prepared"
	Cancelling Phase = "cancelling"
	window           = 8
)

var ErrSpace = errors.New("insufficient staging space")

// Receiver needs an independently authorized, trusted store and host adapter.
// Calls on the same task fail fast while any other call holds its record lock.
type Receiver struct {
	PlanStore
	io diskWrites
}

type diskWrites struct {
	writeAt func(*os.File, []byte, int64) (int, error)
	sync    func(*os.File) error
}

func (d diskWrites) write(f *os.File, p []byte, off int64) error {
	write := d.writeAt
	if write == nil {
		write = (*os.File).WriteAt
	}
	n, err := write(f, p, off)
	if err == nil && n != len(p) {
		return io.ErrShortWrite
	}
	return err
}

func (d diskWrites) flush(f *os.File) error {
	if d.sync != nil {
		return d.sync(f)
	}
	return f.Sync()
}

// Only sequential new data is credited. Before rewriting a damaged range
// below Through, persist its invalidation. This bounds recovery metadata
// even for alternating holes and prevents a failed repair from reviving an
// old acknowledgement merely because unsynced data is in the page cache.
type progress struct {
	Plan               [32]byte
	DataID, SnapshotID fileID
	Phase              Phase
	Through            int64 // exclusive block index
	Repair             BlockRange
	Staged             FileVersion
	RepairedBytes      uint64 // additional durable body writes below Through
}

type BlockRange struct{ First, Count int64 }

func (r record) folder(root *os.Root) task {
	return task{root: root, dir: filepath.Join(planDir, r.Dir)}
}

func (r record) part() string {
	return filepath.Join(filepath.Dir(filepath.FromSlash(r.Offer.Target)), privatePrefix+r.Dir+".part")
}

func (r *record) initReceiver(t *staging) error {
	data, err := t.newFile("data")
	if err != nil {
		return err
	}
	r.DataID, err = r.disk.Identity(data)
	if err = finish(data, err); err != nil {
		return err
	}
	if r.DataID == (fileID{}) {
		return ErrIntegrity
	}
	plan, err := planHash(r.Offer)
	if err != nil {
		return err
	}
	p := progress{Plan: plan, DataID: r.DataID, Phase: Opened}
	f, err := t.newFile("progress")
	if err != nil {
		return err
	}
	return r.writeProgress(f, &p, diskWrites{})
}

// Plan readers hold no receiver lock. A writer can atomically replace
// progress between Lstat and Open, or unlink the reader's open snapshot.
// Retry only a proven switch to a different regular file. Each attempt
// checks the entire snapshot, including its identity and exact link count.
func (r record) sharedProgress(ctx context.Context, root *os.Root) (progress, error) {
	t := r.folder(root)
	name := t.path("progress")
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() {
		return progress{}, errors.Join(ErrIntegrity, err)
	}
	for range 3 {
		if err := ctx.Err(); err != nil {
			return progress{}, err
		}
		p, err := r.progress(root)
		if err == nil {
			return p, nil
		}
		after, statErr := root.Lstat(name)
		if statErr != nil || !after.Mode().IsRegular() || os.SameFile(before, after) {
			return progress{}, errors.Join(err, statErr)
		}
		before = after
	}
	return progress{}, ErrBusy
}

// Locked receiver operations must fail on any unexpected replacement.
func (r record) progress(root *os.Root) (progress, error) {
	t := r.folder(root)
	f, err := t.file(t.path("progress"), os.O_RDONLY)
	if err != nil {
		return progress{}, errors.Join(ErrIntegrity, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return progress{}, err
	}
	if len(data) <= sha256.Size || len(data) == 4096 {
		return progress{}, ErrIntegrity
	}
	raw := data[:len(data)-sha256.Size]
	var p progress
	plan, err := planHash(r.Offer)
	if err != nil {
		return progress{}, err
	}
	if sha256.Sum256(raw) != [32]byte(data[len(raw):]) || json.Unmarshal(raw, &p) != nil ||
		p.Plan != plan || p.DataID == (fileID{}) || p.DataID != r.DataID || p.Through < 0 || p.Through > r.Offer.Blocks() ||
		p.Repair.Count < 0 || p.Repair.Count > window || p.Repair.First < 0 || p.Repair.First > p.Through-p.Repair.Count {
		return progress{}, ErrIntegrity
	}
	if err := r.owned(f, p.SnapshotID, 1); err != nil {
		return progress{}, err
	}
	switch p.Phase {
	case Opened:
		if p.Through != 0 || p.Repair != (BlockRange{}) {
			return progress{}, ErrIntegrity
		}
	case Receiving, Cancelling, Cancelled:
	case Prepared, intent, Unpublished, receipted, Committed:
		if p.Through != r.Offer.Blocks() || p.Repair != (BlockRange{}) ||
			p.Staged.Size != r.Offer.Version.Size || p.Staged.Modified.IsZero() ||
			p.Staged.SHA256 != r.Offer.Version.SHA256 || p.Phase != Prepared && r.Previous != nil {
			return progress{}, ErrIntegrity
		}
	default:
		return progress{}, ErrIntegrity
	}
	return p, nil
}

func (r record) writeProgress(f *os.File, p *progress, d diskWrites) error {
	id, err := r.disk.Identity(f)
	if err != nil || id == (fileID{}) {
		return errors.Join(ErrIntegrity, err, f.Close())
	}
	p.SnapshotID = id
	raw, err := json.Marshal(p)
	if err == nil {
		sum := sha256.Sum256(raw)
		err = d.write(f, append(raw, sum[:]...), 0)
	}
	if err == nil {
		err = d.flush(f)
	}
	return errors.Join(err, f.Close())
}

// A crash can leave a temporary snapshot. Bound the number and never
// reclaim one from a different attempt on the strength of its name.
func (t *receiveTask) persist(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root := t.files.root
	var f *os.File
	var err error
	var name string
	for i := range 8 {
		name = "progress-" + strconv.Itoa(i)
		f, err = t.files.newFile(name)
		if !os.IsExist(err) {
			break
		}
	}
	if err != nil {
		return err
	}
	created, err := f.Stat()
	if err != nil {
		return errors.Join(err, f.Close())
	}
	next := t.p
	err = t.writeProgress(f, &next, t.io)
	verify := func() error {
		if err := t.checkDirs(root, t.record); err != nil {
			return err
		}
		file, err := t.files.file(t.files.path(name), os.O_RDONLY)
		if err != nil {
			return err
		}
		st, e := file.Stat()
		if e != nil || !os.SameFile(st, created) {
			return errors.Join(ErrIntegrity, e, file.Close())
		}
		return errors.Join(t.owned(file, next.SnapshotID, 1), file.Close())
	}
	if e := verify(); e != nil {
		return errors.Join(err, e)
	}
	if err == nil {
		var old progress
		old, err = t.progress(root)
		if err == nil && old.SnapshotID != t.p.SnapshotID {
			err = ErrIntegrity
		}
	}
	var dir *os.File
	if err == nil {
		dir, err = root.Open(t.files.dir)
	}
	if dir != nil {
		defer dir.Close()
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = t.Disk.Checkpoint(dir, name, "progress")
	}
	if err != nil {
		if e := verify(); e != nil {
			return errors.Join(err, e)
		}
		return errors.Join(err, root.Remove(t.files.path(name)))
	}
	if err = t.Disk.SyncDir(dir); err != nil {
		return err
	}
	actual, err := t.progress(root)
	if err != nil || actual != next {
		return errors.Join(ErrIntegrity, err)
	}
	t.p = next
	return ctx.Err()
}

type receiveTask struct {
	Receiver
	record
	files     task
	p         progress
	data      *os.File
	pages     *os.File
	page      []byte
	pageIndex int64
}

func (s Receiver) run(ctx context.Context, b Binding, o Offer, fn func(*receiveTask) error) error {
	if b != o.Binding || !o.valid() {
		return ErrBinding
	}
	return s.locked(ctx, b, o.ID, &o, fn)
}

func (s Receiver) locked(ctx context.Context, b Binding, id [16]byte, expected *Offer, fn func(*receiveTask) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.Disk == nil || !b.valid() || id == [16]byte{} {
		return ErrBinding
	}
	root, err := s.root(false)
	if err != nil {
		return err
	}
	defer root.Close()
	r, err := s.scanRecords(ctx, root, b, id, nil)
	if err != nil {
		return err
	}
	if r.Phase != Opened || expected != nil && r.Offer != *expected {
		return ErrBinding
	}
	t := &receiveTask{Receiver: s, record: r, files: r.folder(root), pageIndex: -1}
	lock, err := t.files.file(t.files.path("record"), os.O_RDWR)
	if err != nil {
		return err
	}
	defer lock.Close()
	ok, err := s.Disk.TryLock(lock)
	if err != nil {
		return err
	}
	if !ok {
		return ErrBusy
	}
	if err = r.owned(lock, r.RecordID, 2); err != nil {
		return err
	}
	if err = s.checkDirs(root, r); err != nil {
		return err
	}
	if t.p, err = r.progress(root); err != nil {
		return err
	}
	err = fn(t)
	if t.pages != nil {
		err = errors.Join(err, t.pages.Close())
	}
	if t.data != nil {
		err = errors.Join(err, t.data.Close())
	}
	return err
}

func (t *receiveTask) check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := t.checkDirs(t.files.root, t.record); err != nil {
		return err
	}
	lock, err := t.files.file(t.files.path("record"), os.O_RDONLY)
	if err != nil {
		return errors.Join(ErrIntegrity, err)
	}
	if err = errors.Join(t.owned(lock, t.RecordID, 2), lock.Close()); err != nil {
		return err
	}
	if err := t.target(ctx, t.files.root, &t.record, nil); err != nil {
		return err
	}
	if t.pages != nil {
		current, err := t.record.pages(t.files.root)
		if err != nil {
			return err
		}
		if err = current.Close(); err != nil {
			return err
		}
	}
	if t.data == nil {
		return nil
	}
	st, err := t.data.Stat()
	if err != nil || st.Size() > t.Offer.Version.Size || st.Mode().Perm()&0222 == 0 {
		return errors.Join(ErrIntegrity, err)
	}
	for _, name := range []string{t.part(), t.files.path("data")} {
		info, err := t.files.root.Lstat(name)
		if err != nil || !os.SameFile(st, info) {
			return errors.Join(ErrIntegrity, err)
		}
	}
	if err := t.owned(t.data, t.DataID, 2); err != nil {
		return err
	}
	return ctx.Err()
}

func (t *receiveTask) space(needed int64) error {
	dir := filepath.Dir(filepath.Join(t.Root, t.part()))
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0222 == 0 {
		return errors.Join(ErrTarget, err)
	}
	free, total, err := t.Disk.Space(dir)
	if err != nil {
		return err
	}
	reserve := max(uint64(1<<30), total/50)
	if free < reserve || free-reserve < uint64(needed)+recordLimit {
		return ErrSpace
	}
	return nil
}

func (t *receiveTask) start(ctx context.Context, write bool) error {
	if !t.p.active() {
		return ErrState
	}
	if err := t.check(ctx); err != nil {
		return err
	}
	var err error
	root := t.files.root
	t.pages, err = t.record.pages(root)
	if err != nil {
		return err
	}
	if err = t.Offer.verifyManifest(ctx, t.pages); err != nil {
		return err
	}

	if write {
		var remaining int64
		if t.p.Through < t.Offer.Blocks() {
			remaining = t.Offer.Version.Size - t.p.Through*BlockSize
		}
		if err = t.space(remaining); err != nil {
			return err
		}
	}
	pin := t.files.path("data")
	flags := os.O_RDONLY
	if write {
		flags = os.O_RDWR
	}
	t.data, err = t.files.file(pin, flags)
	if err != nil {
		return errors.Join(ErrIntegrity, err)
	}
	if t.p.Phase == Opened {
		// The private exclusive inode proves ownership even across a crash
		// between linking its sibling and publishing the first checkpoint.
		_, err = root.Lstat(t.part())
		if os.IsNotExist(err) {
			if err = t.owned(t.data, t.DataID, 1); err != nil {
				return err
			}
			if !write {
				err = t.data.Close()
				t.data = nil
				return err
			}
			if err = root.Link(pin, t.part()); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if !write {
			return t.check(ctx)
		}
		if err = t.syncDir(root, filepath.Dir(t.part())); err != nil {
			return err
		}
		if err = t.check(ctx); err != nil {
			return err
		}
		t.p.Phase = Receiving
		return t.persist(ctx)
	}
	return t.check(ctx)
}
