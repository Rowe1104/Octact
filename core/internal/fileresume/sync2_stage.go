//go:build octact_native

package fileresume

import (
	"context"
	"crypto/rand"
	"errors"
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

func (t *staging) discard() error {
	if err := t.check(); err != nil {
		return err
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
	r.Dir = "task-" + rand.Text()
	t := &staging{task: &task{root: root, dir: filepath.Join(planDir, r.Dir)}, owned: make(map[string]os.FileInfo)}
	t.journal, err = root.Lstat(planDir)
	if err != nil || !t.journal.IsDir() {
		return status, errors.Join(ErrIntegrity, err)
	}
	if err = root.Mkdir(t.dir, 0700); err != nil {
		return status, err
	}
	t.directory, err = root.Lstat(t.dir)
	if err != nil || !t.directory.IsDir() {
		return status, errors.Join(ErrIntegrity, err)
	}
	published := false
	defer func() {
		if !published {
			if cleanup := t.discard(); cleanup != nil {
				status = PlanStatus{}
				err = errors.Join(err, cleanup)
			}
		}
	}()
	r.disk = s.Disk
	if r.RootID, err = s.privateDir(root, "."); err != nil {
		return status, err
	}
	if r.JournalID, err = s.privateDir(root, planDir); err != nil {
		return status, err
	}
	if r.DirID, err = s.privateDir(root, t.dir); err != nil {
		return status, err
	}
	if err = build(t, &r); err != nil {
		return status, err
	}
	if !r.Offer.valid() {
		return status, ErrBinding
	}
	if err = t.check(); err != nil {
		return status, err
	}
	if err = r.verifyPages(ctx, root); err != nil {
		return status, err
	}
	if err = s.checkDirs(root, r); err != nil {
		return status, err
	}
	winner, err := s.publish(ctx, t, r)
	if err != nil {
		return status, err
	}
	if winner.Dir != r.Dir {
		return s.verify(ctx, root, winner)
	}
	published = true
	if err = s.syncDir(root, planDir); err != nil {
		return status, err
	}
	if err = s.syncDir(root, "."); err != nil {
		return status, err
	}
	return winner.PlanStatus, nil
}
