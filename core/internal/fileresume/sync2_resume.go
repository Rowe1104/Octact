//go:build octact_native

package fileresume

import (
	"context"
	"crypto/sha256"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
)

type Progress struct {
	Phase                     Phase
	ReusedBytes, MissingBytes int64
}

func (t *receiveTask) validBlock(ctx context.Context, i int64, buf []byte, whole hash.Hash) (bool, error) {
	off, left, _ := t.Offer.Block(i)
	h := sha256.New()
	for left > 0 {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		b := buf[:min(int64(len(buf)), left)]
		_, err := t.data.ReadAt(b, off)
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		h.Write(b)
		if whole != nil {
			whole.Write(b)
		}
		off += int64(len(b))
		left -= int64(len(b))
	}
	want, err := t.digest(i)
	return [32]byte(h.Sum(nil)) == want, err
}

// Snapshot the initial frontier. A callback can fill holes as they are
// discovered, without buffering a bitmap or re-reading newly sent data.
func (t *receiveTask) scan(ctx context.Context, verifyWhole bool, missing func(BlockRange) error) (Progress, error) {
	p := t.p
	status := Progress{Phase: p.Phase, MissingBytes: t.Offer.Version.Size}
	var whole hash.Hash
	if verifyWhole || p.Phase == Prepared {
		whole = sha256.New()
	}
	var pending BlockRange
	flush := func() error {
		if pending.Count == 0 || missing == nil {
			return nil
		}
		r := pending
		pending = BlockRange{}
		return missing(r)
	}
	buf := make([]byte, sliceSize)
	for i := int64(0); i < p.Through; i++ {
		if err := ctx.Err(); err != nil {
			return Progress{}, err
		}
		valid := false
		if i < p.Repair.First || i >= p.Repair.First+p.Repair.Count {
			var err error
			valid, err = t.validBlock(ctx, i, buf, whole)
			if err != nil {
				return Progress{}, err
			}
		}
		if valid {
			_, n, _ := t.Offer.Block(i)
			status.ReusedBytes += n
			status.MissingBytes -= n
		} else if missing != nil {
			if pending.Count == 0 {
				pending.First = i
			}
			pending.Count++
		}
		if valid || pending.Count == window {
			if err := flush(); err != nil {
				return Progress{}, err
			}
		}
	}
	if err := flush(); err != nil {
		return Progress{}, err
	}
	if missing != nil {
		for i := p.Through; i < t.Offer.Blocks(); i += window {
			if err := ctx.Err(); err != nil {
				return Progress{}, err
			}
			if err := missing(BlockRange{i, min(window, t.Offer.Blocks()-i)}); err != nil {
				return Progress{}, err
			}
		}
	}
	if status.MissingBytes > 0 {
		if status.Phase == Prepared {
			status.Phase = Receiving
		}
	} else if whole != nil && [32]byte(whole.Sum(nil)) != t.Offer.Version.SHA256 {
		return Progress{}, ErrIntegrity
	}
	return status, ctx.Err()
}

// Resume performs no writes. Missing receives bounded ranges of block
// indices. Discard the entire result if any check fails.
func (s Receiver) Resume(ctx context.Context, b Binding, o Offer, source Source, missing func(BlockRange) error) (Progress, error) {
	var st Progress
	err := s.run(ctx, b, o, func(t *receiveTask) error {
		if !t.p.active() {
			if _, err := t.finalStatus(t.p); err != nil {
				return err
			}
			st.Phase = t.p.Phase
			return nil
		}
		if err := checkSender(ctx, b, o, source); err != nil {
			return err
		}
		if err := t.start(ctx, false); err != nil {
			return err
		}
		var err error
		st, err = t.scan(ctx, false, missing)
		if err != nil {
			return err
		}
		if missing != nil {
			if err = checkSender(ctx, b, o, source); err != nil {
				return err
			}
		}
		return t.check(ctx)
	})
	if err != nil {
		return Progress{}, err
	}
	return st, nil
}

// Prepare verifies the staged inode and the current sender. It never renames
// the part onto the target, even when replacement was authorized.
func (s Receiver) Prepare(ctx context.Context, b Binding, o Offer, source Source) error {
	return s.run(ctx, b, o, func(t *receiveTask) error {
		if t.p.Through != o.Blocks() || t.p.Repair.Count != 0 {
			return ErrState
		}
		if t.p.Phase == Opened {
			if err := checkSender(ctx, b, o, source); err != nil {
				return err
			}
		}
		if err := t.start(ctx, true); err != nil {
			return err
		}
		before, err := t.data.Stat()
		if err != nil || before.Size() != o.Version.Size {
			return errors.Join(ErrIntegrity, err)
		}
		st, err := t.scan(ctx, true, nil)
		if err != nil || st.MissingBytes != 0 {
			return errors.Join(ErrIntegrity, err)
		}
		if err = checkSender(ctx, b, o, source); err != nil {
			return err
		}
		if err = t.io.flush(t.data); err != nil {
			return err
		}
		if err = t.check(ctx); err != nil {
			return err
		}
		after, err := t.data.Stat()
		if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
			return errors.Join(ErrIntegrity, err)
		}
		if err = t.space(0); err != nil {
			return err
		}
		t.p.Phase = Prepared
		t.p.Staged = FileVersion{Size: after.Size(), Modified: after.ModTime().UTC(), SHA256: o.Version.SHA256}
		if err = t.persist(ctx); err != nil {
			return err
		}
		return t.check(ctx)
	})
}

// Cancel fences future writes before cleanup. Only a durable terminal
// checkpoint releases the target. A failed cleanup may be resumed explicitly.
func (s Receiver) Cancel(ctx context.Context, b Binding, o Offer) error {
	return s.run(ctx, b, o, func(t *receiveTask) error {
		if t.p.Phase == Cancelled {
			return t.syncDir(t.files.root, t.files.dir)
		}
		if !t.p.active() && t.p.Phase != Cancelling && t.p.Phase != Unpublished {
			return ErrState
		}
		if t.p.Phase != Cancelling {
			if err := t.check(ctx); err != nil {
				return err
			}
			t.p.Phase = Cancelling
			if err := t.persist(ctx); err != nil {
				return err
			}
		}
		if err := t.syncDir(t.files.root, t.files.dir); err != nil {
			return err
		}
		if err := t.inspect(ctx, false); err != nil {
			return err
		}
		// A prior cancellation may have lost the parent sync after unlink.
		if err := t.syncDir(t.files.root, filepath.Dir(t.part())); err != nil {
			return err
		}
		if err := t.inspect(ctx, true); err != nil {
			return err
		}
		t.p.Phase = Cancelled
		return t.persist(ctx)
	})
}

// Inspect the full set, then recheck immediately before each unlink. A
// missing name can indicate a previous interrupted cleanup. Keep any
// surviving pin of a displaced target and all ambiguous entries.
func (t *receiveTask) inspect(ctx context.Context, remove bool) error {
	root := t.files.root
	if err := t.checkDirs(root, t.record); err != nil {
		return err
	}
	dst := filepath.FromSlash(t.Offer.Target)
	parent, err := t.parent(root, dst)
	if err != nil || parent != t.ParentID {
		return errors.Join(ErrTarget, err)
	}
	check := func(name string, id fileID, links uint64) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		f, err := t.files.file(name, os.O_RDONLY)
		if err != nil {
			return errors.Join(ErrIntegrity, err)
		}
		if err = errors.Join(t.owned(f, id, links), f.Close()); err != nil {
			return err
		}
		if remove {
			if err = root.Remove(name); err != nil {
				return err
			}
			return t.syncDir(root, filepath.Dir(name))
		}
		return nil
	}
	pin := t.files.path("data")
	links := uint64(1)
	if _, err = root.Lstat(t.part()); err == nil {
		if err = check(t.part(), t.DataID, 2); err != nil {
			return err
		}
		if !remove {
			links = 2
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if _, err = root.Lstat(pin); links == 2 || !os.IsNotExist(err) {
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
		if _, err = root.Lstat(prev); !os.IsNotExist(err) {
			if err = t.target(ctx, root, &t.record, nil); err != nil {
				return err
			}
			if err = check(prev, t.PreviousID, 2); err != nil {
				return err
			}
		}
	}
	pages := t.files.path("pages")
	if _, err = root.Lstat(pages); !os.IsNotExist(err) {
		return check(pages, t.PagesID, 1)
	}
	return nil
}
