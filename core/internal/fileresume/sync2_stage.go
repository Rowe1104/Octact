//go:build octact_native

package fileresume

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Keep the same root from preflight through publication. A failed import
// may remove only names it created, never an entire tree by pathname.
type staging struct {
	*task
	journal, directory os.FileInfo
	owned              map[string]os.FileInfo
}

func (t *staging) newFile(name string) (*os.File, error) {
	f, err := t.task.newFile(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	t.owned[name] = info
	return f, nil
}

func (t *staging) check() error {
	for name, want := range map[string]os.FileInfo{planDir: t.journal, t.dir: t.directory} {
		got, err := t.root.Lstat(name)
		if err != nil || !got.IsDir() || !os.SameFile(got, want) {
			return errors.Join(ErrIntegrity, err)
		}
	}
	for name, want := range t.owned {
		got, err := t.root.Lstat(t.path(name))
		if err != nil || !got.Mode().IsRegular() || !os.SameFile(got, want) {
			return errors.Join(ErrIntegrity, err)
		}
	}
	return nil
}

func (t *staging) discard(r record) error {
	if err := t.check(); err != nil {
		return err
	}
	// A concurrent replacement could leave the private link as the only
	// remaining name for the old source or target. Preserve it for review.
	for pin, path := range map[string]string{"previous": r.Offer.Target, "source": r.Offer.Source} {
		if original, ok := t.owned[pin]; ok {
			st, err := t.root.Lstat(filepath.FromSlash(path))
			if err != nil || !os.SameFile(st, original) {
				return errors.Join(ErrIntegrity, err)
			}
		}
	}
	for name := range t.owned {
		if err := t.root.Remove(t.path(name)); err != nil {
			return err
		}
	}
	return t.root.Remove(t.dir)
}

func (s PlanStore) stage(ctx context.Context, root *os.Root, r record, build func(*staging, *record) error) (status PlanStatus, err error) {
	if err = ctx.Err(); err != nil {
		return status, err
	}
	if r.Phase == Opened {
		r.Dir = fmt.Sprintf("task-%d-%s", r.Offer.Version.Size, rand.Text())
	} else {
		r.Dir = "task-" + rand.Text()
	}
	t := &staging{task: &task{root: root, dir: filepath.Join(planDir, r.Dir)}, owned: make(map[string]os.FileInfo)}
	t.journal, err = root.Lstat(planDir)
	if err != nil || !t.journal.IsDir() {
		return status, errors.Join(ErrIntegrity, err)
	}
	if r.Phase == Opened {
		err = s.reserve(ctx, root, r)
	} else {
		err = root.Mkdir(t.dir, 0700)
	}
	if err != nil {
		return status, err
	}
	t.directory, err = root.Lstat(t.dir)
	if err != nil || !t.directory.IsDir() {
		return status, errors.Join(ErrIntegrity, err)
	}
	// Keep page callbacks and hashing outside the accounting lock. Publish
	// or discard under that same lock so no scan sees an unlinked record.
	buildErr := s.buildStage(ctx, t, &r, build)
	var winner record
	finishStage := func() error {
		if buildErr == nil {
			winner, buildErr = s.publish(ctx, t, r)
			if buildErr == nil && winner.Dir == r.Dir {
				// A failed directory barrier does not undo a visible slot.
				if err := s.syncDir(root, planDir); err != nil {
					return err
				}
				return s.syncDir(root, ".")
			}
		}
		return t.discard(r)
	}
	if r.Phase == Opened {
		err = s.accounting(context.WithoutCancel(ctx), root, finishStage)
	} else {
		err = finishStage()
	}
	if err != nil || buildErr != nil {
		return status, errors.Join(buildErr, err)
	}
	if winner.Dir != r.Dir {
		return s.verify(ctx, root, winner)
	}
	return winner.PlanStatus, nil
}

func (s PlanStore) buildStage(ctx context.Context, t *staging, r *record, build func(*staging, *record) error) error {
	root := t.root
	var err error
	r.disk = s.Disk
	if r.RootID, err = s.privateDir(root, "."); err != nil {
		return err
	}
	if r.JournalID, err = s.privateDir(root, planDir); err != nil {
		return err
	}
	if r.DirID, err = s.privateDir(root, t.dir); err != nil {
		return err
	}
	if err = build(t, r); err != nil {
		return err
	}
	if !r.Offer.valid() {
		return ErrBinding
	}
	if err = t.check(); err != nil {
		return err
	}
	if err = r.verifyPages(ctx, root); err != nil {
		return err
	}
	return s.checkDirs(root, *r)
}
