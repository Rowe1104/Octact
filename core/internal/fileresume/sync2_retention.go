//go:build octact_native

package fileresume

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const (
	partialLifetime       = 24 * time.Hour
	receiptLifetime       = 7 * 24 * time.Hour
	expiring        Phase = "expiring"
	retiring        Phase = "retiring"
	// Expired is a permanent query-only tombstone. It says nothing about
	// whether the file was delivered.
	Expired Phase = "expired"
)

func (p progress) released() bool {
	return p.Phase == Cancelled || p.Phase == Committed || p.Phase == retiring || p.Phase == Expired
}

func (s Receiver) clock() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// CollectSynthetic operates on one independently authorized test task. No
// directory sweep, no timer. Never infer failure from a missing receipt.
func (s Receiver) CollectSynthetic(ctx context.Context, b Binding, o Offer) error {
	return s.run(ctx, b, o, func(t *receiveTask) error {
		p := t.p
		ttl := partialLifetime
		fence := expiring
		switch p.Phase {
		case Cancelled, Expired:
			return t.syncDir(t.files.root, t.files.dir)
		case expiring, retiring:
			return t.clean(ctx, Expired)
		case Opened, Receiving:
		case Committed:
			ttl, fence = receiptLifetime, retiring
		case intent, receipted:
			return ErrUnknown
		default:
			// Prepared can be the last evidence when both wire endpoints have
			// fenced a commit. Unpublished and Cancelling need explicit Cancel.
			return ErrState
		}
		if s.clock().Sub(p.Updated) < ttl {
			return nil
		}
		if err := t.inspect(ctx, false); err != nil {
			return err
		}
		if err := t.mark(ctx, fence); err != nil {
			return err
		}
		return t.clean(ctx, Expired)
	})
}

// A durable fence lets an interrupted cleanup resume. An old receipt
// never owns the current destination, its parent or a reused sibling name.
func (t *receiveTask) clean(ctx context.Context, final Phase) error {
	if err := t.syncDir(t.files.root, t.files.dir); err != nil {
		return err
	}
	if err := t.inspect(ctx, false); err != nil {
		return err
	}
	if t.p.Phase != retiring {
		// A prior attempt may have lost the parent sync after unlink.
		if err := t.syncDir(t.files.root, filepath.Dir(t.part())); err != nil {
			return err
		}
	}
	if err := t.inspect(ctx, true); err != nil {
		return err
	}
	// Preserve the immutable record binding and snapshot identity. Drop
	// delivery counters and the historical receipt from the final snapshot.
	t.p = progress{Plan: t.p.Plan, DataID: t.DataID, Updated: t.p.Updated, SnapshotID: t.p.SnapshotID}
	return t.mark(ctx, final)
}

// A directory sync may have failed, or an earlier cleanup may have
// stopped mid-way. Recheck the locked journal and the exact durable fence
// before unlinking any name, including after a previous unlink barrier.
func (t *receiveTask) checkFence(ctx context.Context) error {
	root := t.files.root
	r, err := t.scanRecords(ctx, root, t.Offer.Binding, t.Offer.ID, nil)
	if err != nil || r.RecordID != t.RecordID || r.Offer != t.Offer || r.DirID != t.DirID {
		return errors.Join(ErrIntegrity, err)
	}
	p, err := r.progress(root)
	if err != nil || p != t.p {
		return errors.Join(ErrIntegrity, err)
	}
	return ctx.Err()
}

// Inspect the full set, then recheck immediately before each unlink. A
// missing name can indicate a previous interrupted cleanup. Keep any
// surviving pin of a displaced target and all ambiguous entries.
func (t *receiveTask) inspect(ctx context.Context, remove bool) error {
	root := t.files.root
	if err := t.checkDirs(root, t.record); err != nil {
		return err
	}
	// After the durable fence no new lookup can pass readPages. Check
	// existing readers before removing even the first data link.
	pages := t.files.path("pages")
	resuming := t.p.Phase == Cancelling || t.p.Phase == expiring || t.p.Phase == retiring
	receipt := t.p.Phase == Committed || t.p.Phase == retiring
	if !remove {
		f, err := t.files.file(pages, os.O_RDONLY)
		if err == nil {
			if err := t.owned(f, t.PagesID, 1); err != nil {
				return errors.Join(err, f.Close())
			}
			ok, err := t.Disk.TryLock(f)
			if err = errors.Join(err, f.Close()); err != nil || !ok {
				return errors.Join(ErrBusy, err)
			}
		} else if !resuming || !os.IsNotExist(err) {
			return errors.Join(ErrIntegrity, err)
		}
	}
	check := func(name string, id fileID, links uint64) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if remove {
			if err := t.checkFence(ctx); err != nil {
				return err
			}
		}
		f, err := t.files.file(name, os.O_RDONLY)
		if err != nil {
			return errors.Join(ErrIntegrity, err)
		}
		if err := errors.Join(t.owned(f, id, links), f.Close()); err != nil {
			return err
		}
		if remove {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := root.Remove(name); err != nil {
				return err
			}
			return t.syncDir(root, filepath.Dir(name))
		}
		return nil
	}
	pin := t.files.path("data")
	if receipt {
		if _, err := root.Lstat(pin); !os.IsNotExist(err) {
			return errors.Join(ErrIntegrity, err)
		}
		if _, err := root.Lstat(pages); resuming && os.IsNotExist(err) {
			return nil
		}
		return check(pages, t.PagesID, 1)
	}
	dst := filepath.FromSlash(t.Offer.Target)
	parent, err := t.parent(root, dst)
	if err != nil || parent != t.ParentID {
		return errors.Join(ErrTarget, err)
	}
	links := uint64(1)
	if _, err = root.Lstat(t.part()); err == nil {
		if err = check(t.part(), t.DataID, 2); err != nil {
			return err
		}
		if !remove {
			links = 2
		}
	} else if !os.IsNotExist(err) || !resuming && t.p.Phase != Opened {
		return err
	}
	if _, err = root.Lstat(pin); !resuming || links == 2 || !os.IsNotExist(err) {
		if err = check(pin, t.DataID, links); err != nil {
			return err
		}
	}
	if t.Previous == nil {
		if _, err = root.Lstat(dst); !os.IsNotExist(err) {
			return errors.Join(ErrTarget, err)
		}
	} else {
		prev := t.files.path("previous")
		if _, err = root.Lstat(prev); !resuming || !os.IsNotExist(err) {
			if err = t.target(ctx, root, &t.record, nil); err != nil {
				return err
			}
			if err = check(prev, t.PreviousID, 2); err != nil {
				return err
			}
		}
	}
	if _, err = root.Lstat(pages); !resuming || !os.IsNotExist(err) {
		return check(pages, t.PagesID, 1)
	}
	return nil
}
