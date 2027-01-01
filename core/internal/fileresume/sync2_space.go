//go:build octact_native

package fileresume

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// One trusted receiver root per volume. Bound even tiny tasks and retained
// tombstones. Never evict a record to make room for another ID.
const (
	maxTasks          = 256
	maxStaging        = 4 << 40
	maxManifests      = 256 << 20
	maxHeavy          = 2
	metadataAllowance = 2 * recordLimit
)

// Usage is a local snapshot. Allocated only credits verified private data
// up to the durable frontier. Reserved includes outstanding body bytes,
// pending imports and headroom for progress snapshots.
type Usage struct {
	Records, Pending, Active, Receipts      int
	Staging, Allocated, Manifests, Reserved uint64
}

func (u *Usage) add(o Offer, pending bool, allocated uint64) error {
	size := uint64(o.Version.Size)
	if size > maxStaging-u.Staging {
		return ErrSpace
	}
	if u.Active >= maxHeavy || u.Records+u.Pending >= maxTasks && pending {
		return ErrBusy
	}
	u.Active++
	u.Staging += size
	u.Allocated += allocated
	u.Reserved += size - allocated + metadataAllowance
	if pending {
		u.Pending++
		u.Manifests += o.manifestBytes()
		u.Reserved += o.manifestBytes()
		if u.Manifests > maxManifests {
			return ErrSpace
		}
	}
	return nil
}

func (o Offer) manifestBytes() uint64 { return uint64(o.Blocks()+o.Pages()) * sha256.Size }

// The stable lock is never renamed or unlinked. No peer callback, hashing,
// or acquisition of a task lock inside this critical section.
func (s PlanStore) accounting(ctx context.Context, root *os.Root, fn func() error) error {
	if s.Disk == nil {
		return ErrBinding
	}
	name := filepath.Join(planDir, "accounting.lock")
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if os.IsExist(err) {
		f, err = (&task{root: root}).file(name, os.O_RDWR)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != 0 {
		return errors.Join(ErrIntegrity, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		ok, err := s.Disk.TryLock(f)
		if err != nil {
			return err
		}
		if ok {
			if err := checkRoot(root); err != nil {
				return err
			}
			if _, err := s.privateDir(root, "."); err != nil {
				return err
			}
			if _, err := s.privateDir(root, planDir); err != nil {
				return err
			}
			if err := s.Disk.Private(f, false); err != nil {
				return errors.Join(ErrBinding, err)
			}
			current, err := root.Lstat(name)
			if err != nil || !os.SameFile(st, current) {
				return errors.Join(ErrIntegrity, err)
			}
			links, err := s.Disk.Links(f)
			if err != nil || links != 1 {
				return errors.Join(ErrIntegrity, err)
			}
			return fn()
		}
		if time.Now().After(deadline) {
			return ErrBusy
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
}

func (s PlanStore) allocated(root *os.Root, r record, p progress) (uint64, error) {
	if p.Through == 0 {
		return 0, nil
	}
	t := r.folder(root)
	f, err := t.file(t.path("data"), os.O_RDONLY)
	// Cancellation or receipt publication can remove the pin concurrently.
	// Charge the full body whenever we cannot prove any allocation.
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if err := r.owned(f, r.DataID, 0); err != nil {
		return 0, err
	}
	st, err := f.Stat()
	if err != nil || st.Size() < 0 || st.Size() > r.Offer.Version.Size {
		return 0, errors.Join(ErrIntegrity, err)
	}
	n, err := s.Disk.Allocated(f)
	frontier := uint64(p.Through) * BlockSize
	return min(n, frontier, uint64(st.Size())), err
}

// Rebuild from the journal and pending directories under the admission lock.
// A directory without a slot is still charged after a process dies during
// import. Never fill holes or ignore an orphaned published record.
func (s PlanStore) usage(ctx context.Context, root *os.Root, locked *receiveTask) (Usage, error) {
	var u Usage
	dir, err := root.Open(planDir)
	if err != nil {
		return u, err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(2*maxTasks + 2)
	if err != nil && err != io.EOF {
		return u, err
	}
	if len(names) > 2*maxTasks+1 {
		return u, ErrSpace
	}
	dirs := make(map[string]bool)
	for _, name := range names {
		switch {
		case name == "accounting.lock":
			continue
		case strings.HasPrefix(name, "slot-"):
			u.Records++
		case strings.HasPrefix(name, "task-"):
			dirs[name] = true
		default:
			return u, ErrIntegrity
		}
	}
	if len(dirs) > maxTasks || u.Records > len(dirs) {
		return u, ErrIntegrity
	}
	for i := 0; i < u.Records; i++ {
		if err := ctx.Err(); err != nil {
			return u, err
		}
		r, err := s.loadRecord(root, int64(i))
		if err != nil || !dirs[r.Dir] || r.Phase != Opened || r.Offer.Version.Size > maxStaging {
			return u, errors.Join(ErrIntegrity, err)
		}
		delete(dirs, r.Dir)
		var p progress
		if locked != nil && r.Dir == locked.Dir {
			p, err = r.progress(root)
			if err == nil && (r.RecordID != locked.RecordID || p != locked.p) {
				return u, ErrIntegrity
			}
			locked = nil
		} else {
			p, err = r.sharedProgress(ctx, root)
		}
		if err != nil {
			return u, err
		}
		if p.Phase != Cancelled && p.Phase != Expired {
			u.Manifests += r.Offer.manifestBytes()
			if u.Manifests > maxManifests {
				return u, ErrSpace
			}
		}
		if p.Phase == Committed || p.Phase == retiring {
			u.Receipts++
		}
		if p.released() {
			continue
		}
		allocated, err := s.allocated(root, r, p)
		if err != nil {
			return u, err
		}
		if p.Repair.Count > 0 {
			offset := p.Repair.First * BlockSize
			u.Reserved += uint64(min(p.Repair.Count*BlockSize, r.Offer.Version.Size-offset))
		}
		if err := u.add(r.Offer, false, allocated); err != nil {
			return u, err
		}
	}
	if locked != nil {
		return u, ErrIntegrity
	}
	for name := range dirs {
		path := filepath.Join(planDir, name)
		_, err := s.privateDir(root, path)
		if err != nil {
			return u, errors.Join(ErrIntegrity, err)
		}
		if _, err := root.Lstat(filepath.Join(path, "record")); !os.IsNotExist(err) {
			return u, errors.Join(ErrIntegrity, err)
		}
		size, suffix, ok := strings.Cut(strings.TrimPrefix(name, "task-"), "-")
		n, err := strconv.ParseInt(size, 10, 64)
		if !ok || suffix == "" || err != nil || n < 0 || strconv.FormatInt(n, 10) != size {
			return u, ErrIntegrity
		}
		if err := u.add(Offer{Version: version{Size: n}}, true, 0); err != nil {
			return u, err
		}
	}
	return u, ctx.Err()
}

// Usage is for the trusted local owner only. It never releases reservations.
func (s Receiver) Usage(ctx context.Context) (Usage, error) {
	root, err := s.root(false)
	if errors.Is(err, ErrNoPlan) {
		return Usage{}, nil
	}
	if err != nil {
		return Usage{}, err
	}
	defer root.Close()
	var u Usage
	err = s.accounting(ctx, root, func() error {
		var e error
		u, e = s.usage(ctx, root, nil)
		return e
	})
	if err != nil {
		return Usage{}, err
	}
	return u, nil
}

func (s PlanStore) available(root *os.Root, o Offer, u Usage) error {
	dir := filepath.Dir(filepath.FromSlash(o.Target))
	dst, err := s.parent(root, filepath.FromSlash(o.Target))
	if err != nil {
		return err
	}
	st, err := root.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0222 == 0 {
		return errors.Join(ErrTarget, err)
	}
	src, err := s.privateDir(root, planDir)
	if err != nil || src[0] != dst[0] {
		return errors.Join(ErrTarget, err)
	}
	free, total, err := s.Disk.Space(filepath.Join(s.Root, dir))
	if err != nil {
		return err
	}
	margin := max(uint64(1<<30), total/50)
	if free < margin || free-margin < u.Reserved {
		return ErrSpace
	}
	return nil
}

func (t *receiveTask) space(ctx context.Context) error {
	return t.accounting(ctx, t.files.root, func() error {
		u, err := t.usage(ctx, t.files.root, t)
		if err != nil {
			return err
		}
		// Rewrites can require copy-on-write even with no missing tail.
		return t.available(t.files.root, t.Offer, u)
	})
}

// Mkdir reserves space before the first page fetch. Until the immutable
// record is published the directory name carries the whole charge, even
// after the importing process exits.
func (s PlanStore) reserve(ctx context.Context, root *os.Root, r record) error {
	return s.accounting(ctx, root, func() error {
		u, err := s.usage(ctx, root, nil)
		if err != nil {
			return err
		}
		if err = u.add(r.Offer, true, 0); err != nil {
			return err
		}
		if err = s.available(root, r.Offer, u); err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		return root.Mkdir(filepath.Join(planDir, r.Dir), 0700)
	})
}
