//go:build octact_native

package fileresume

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

const (
	// An intact, exclusively managed part proves the atomic move did not
	// take place. Only explicit cancellation may retire this attempt.
	Unpublished Phase = "unpublished"
	// The receipt file has been synced and renamed. Gate release of the
	// reservation on its directory barrier and a separate final marker.
	receipted Phase = "receipted"
)

var ErrReplaceUnsupported = errors.New("conditional replacement unavailable")

// Receipt records historical delivery. Plan binds both peers, generation,
// direction, ID, names, source version, manifest and replacement policy.
// Blocks and Target.Size count logical data, RepairedBytes counts additional
// durable body bytes, not transport traffic or failed writes.
type Receipt struct {
	ID            [16]byte
	Plan          [32]byte
	Target        FileVersion
	FileID        [2]uint64
	Blocks        int64
	RepairedBytes uint64
}

func (p progress) active() bool {
	return p.Phase == Opened || p.Phase == Receiving || p.Phase == Prepared
}

func (r record) finalStatus(p progress) (PlanStatus, error) {
	switch p.Phase {
	case Committed:
		r.Receipt = &Receipt{
			ID: r.Offer.ID, Plan: p.Plan, Target: p.Staged, FileID: p.DataID,
			Blocks: p.Through, RepairedBytes: p.RepairedBytes,
		}
	case Cancelled, Cancelling, Unpublished, Expired:
	default:
		return PlanStatus{}, ErrUnknown
	}
	r.Phase = p.Phase
	return r.PlanStatus, nil
}

func (t *receiveTask) mark(ctx context.Context, phase Phase) error {
	t.p.Phase = phase
	return t.persist(ctx)
}

// Check both names before and after hashing. Neither content equality nor a
// matching timestamp proves which task installed the destination.
func (t *receiveTask) evidence(ctx context.Context, installed bool) error {
	root := t.files.root
	part, target := t.part(), filepath.FromSlash(t.Offer.Target)
	if err := t.checkDirs(root, t.record); err != nil {
		return err
	}
	pin := t.files.path("data")
	f, err := t.files.file(pin, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer f.Close()
	check := func() error {
		parent, err := t.parent(root, target)
		if err != nil || parent != t.ParentID {
			return errors.Join(ErrTarget, err)
		}
		if err := t.owned(f, t.DataID, 2); err != nil {
			return err
		}
		info, err := f.Stat()
		if err != nil || !matches(info, t.p.Staged) {
			return errors.Join(ErrIntegrity, err)
		}
		name := part
		if installed {
			if _, err := root.Lstat(part); !os.IsNotExist(err) {
				return errors.Join(ErrIntegrity, err)
			}
			name = target
		}
		for _, path := range []string{pin, name} {
			st, err := root.Lstat(path)
			if err != nil || !st.Mode().IsRegular() || !os.SameFile(st, info) {
				return errors.Join(ErrIntegrity, err)
			}
		}
		return ctx.Err()
	}
	if err := check(); err != nil {
		return err
	}
	v, err := fingerprint(ctx, f, nil)
	if err != nil || v != t.p.Staged {
		return errors.Join(ErrIntegrity, err)
	}
	return check()
}

func (t *receiveTask) beginCommit(ctx context.Context, source Source) error {
	if t.p.Phase != Prepared {
		if t.p.Phase == intent || t.p.Phase == receipted {
			return ErrUnknown
		}
		return ErrState
	}
	if err := t.start(ctx, true); err != nil {
		return err
	}
	// Even a matching previous version cannot make an unconditional
	// replace safe against a concurrent writer between check and rename.
	if t.Previous != nil {
		return ErrReplaceUnsupported
	}
	if err := checkSender(ctx, t.Offer.Binding, t.Offer, source); err != nil {
		return err
	}
	if err := t.io.flush(t.data); err != nil {
		return err
	}
	if err := t.evidence(ctx, false); err != nil {
		return err
	}
	if err := t.check(ctx); err != nil {
		return err
	}
	err := t.data.Close()
	t.data = nil
	if err != nil {
		return err
	}
	// Include the slot, private record, pin and sibling in the barrier.
	for _, name := range []string{".", planDir, t.files.dir, filepath.Dir(t.part())} {
		if err := t.syncDir(t.files.root, name); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (t *receiveTask) publish(ctx context.Context, source Source) error {
	if err := t.mark(ctx, intent); err != nil {
		return err
	}
	// Repeat after the durable boundary. Revocation must cancel ctx even
	// if a remote sender or the filesystem is blocked during validation.
	if err := checkSender(ctx, t.Offer.Binding, t.Offer, source); err != nil {
		return err
	}
	if err := t.space(ctx); err != nil {
		return err
	}
	if err := t.evidence(ctx, false); err != nil {
		return err
	}
	dir, err := t.files.root.Open(filepath.Dir(t.part()))
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := t.check(ctx); err != nil {
		return err
	}
	id, err := t.Disk.Identity(dir)
	if err != nil || id != t.ParentID {
		return errors.Join(ErrTarget, err)
	}
	current, err := t.progress(t.files.root)
	if err != nil || current != t.p {
		return errors.Join(ErrIntegrity, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return t.Disk.Publish(dir, filepath.Base(t.part()), filepath.Base(filepath.FromSlash(t.Offer.Target)))
}

// Commit never retries publication. Any error past the intent boundary
// requires Receiver.Query with a fresh binding, including a lost response.
func (s Receiver) Commit(ctx context.Context, b Binding, o Offer, source Source) (Receipt, error) {
	var receipt Receipt
	err := s.run(ctx, b, o, func(t *receiveTask) error {
		if err := t.beginCommit(ctx, source); err != nil {
			return err
		}
		if err := t.publish(ctx, source); err != nil {
			return errors.Join(ErrUnknown, err)
		}
		if err := t.confirm(ctx); err != nil {
			return errors.Join(ErrUnknown, err)
		}
		st, err := t.finalStatus(t.p)
		if err != nil {
			return err
		}
		receipt = *st.Receipt
		return nil
	})
	if err != nil {
		return Receipt{}, err
	}
	return receipt, nil
}

func (t *receiveTask) confirm(ctx context.Context) error {
	if t.p.Phase == intent {
		if err := t.syncDir(t.files.root, filepath.Dir(t.part())); err != nil {
			return err
		}
		if err := t.evidence(ctx, true); err != nil {
			return err
		}
		if err := t.mark(ctx, receipted); err != nil {
			return err
		}
	} else if err := t.syncDir(t.files.root, t.files.dir); err != nil {
		return err
	}
	// Keep the reservation while cleanup is incomplete. A crash after
	// unlink leaves a synced receipt and no pin, both safe to recheck.
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := t.retirePin(ctx); err != nil {
		return err
	}
	return t.mark(ctx, Committed)
}

// Only unlink the recorded private name. A target removed or replaced
// after delivery can leave this pin as the last link.
func (t *receiveTask) retirePin(ctx context.Context) error {
	root := t.files.root
	if err := t.checkDirs(root, t.record); err != nil {
		return err
	}
	pin := t.files.path("data")
	f, err := t.files.file(pin, os.O_RDONLY)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	links := uint64(1)
	info, err := f.Stat()
	if err != nil {
		return errors.Join(err, f.Close())
	}
	target := filepath.FromSlash(t.Offer.Target)
	parent, err := t.parent(root, target)
	if err != nil || parent != t.ParentID {
		return errors.Join(ErrTarget, err, f.Close())
	}
	dst, err := root.Lstat(target)
	if err != nil && !os.IsNotExist(err) {
		return errors.Join(err, f.Close())
	}
	if err == nil && os.SameFile(info, dst) {
		links = 2
	}
	if err := errors.Join(t.owned(f, t.DataID, links), f.Close(), ctx.Err()); err != nil {
		return err
	}
	now, err := root.Lstat(pin)
	if err != nil || !os.SameFile(info, now) {
		return errors.Join(ErrIntegrity, err)
	}
	return root.Remove(pin)
}

// Query is the only recovery path. It never contacts the sender, publishes
// a file or resumes a transfer. Repairing local metadata requires a trusted,
// authorized Receiver. PlanStore.Query remains a non-repairing lookup.
func (s Receiver) Query(ctx context.Context, b Binding, id [16]byte) (PlanStatus, error) {
	var st PlanStatus
	err := s.locked(ctx, b, id, nil, func(t *receiveTask) error {
		if t.p.active() {
			if err := t.verifyPages(ctx, t.files.root); err != nil {
				return err
			}
			if err := t.check(ctx); err != nil {
				return err
			}
			st = t.PlanStatus
			st.Phase = t.p.Phase
			return nil
		}
		if t.p.Phase == intent {
			_, err := t.files.root.Lstat(t.part())
			if err == nil {
				if err := t.evidence(ctx, false); err != nil {
					return errors.Join(ErrUnknown, err)
				}
				if err := t.mark(ctx, Unpublished); err != nil {
					return errors.Join(ErrUnknown, err)
				}
			} else if !os.IsNotExist(err) {
				return errors.Join(ErrUnknown, err)
			}
		}
		if t.p.Phase == intent || t.p.Phase == receipted {
			if err := t.confirm(ctx); err != nil {
				return errors.Join(ErrUnknown, err)
			}
		}
		var err error
		st, err = t.finalStatus(t.p)
		return err
	})
	if err != nil {
		return PlanStatus{}, err
	}
	return st, nil
}
