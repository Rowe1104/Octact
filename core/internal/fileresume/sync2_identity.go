//go:build octact_native

package fileresume

import (
	"errors"
	"os"
	"path/filepath"
)

// A synthetic root must be private before any journal access. Keep the
// handle-relative and lexical views in agreement across callbacks.
func (s PlanStore) privateDir(root *os.Root, name string) (fileID, error) {
	st, err := root.Lstat(name)
	if err != nil || !st.IsDir() {
		return fileID{}, errors.Join(ErrBinding, err)
	}
	f, err := root.Open(name)
	if err != nil {
		return fileID{}, err
	}
	defer f.Close()
	got, err := f.Stat()
	if err != nil || !os.SameFile(st, got) {
		return fileID{}, errors.Join(ErrBinding, err)
	}
	if err = s.Disk.Private(f, name == "."); err != nil {
		return fileID{}, errors.Join(ErrBinding, err)
	}
	id, err := s.Disk.Identity(f)
	if err != nil || id == (fileID{}) {
		return fileID{}, errors.Join(ErrIntegrity, err)
	}
	return id, nil
}

func (s PlanStore) checkDirs(root *os.Root, r record) error {
	if err := checkRoot(root); err != nil {
		return err
	}
	for name, want := range map[string]fileID{
		".": r.RootID, planDir: r.JournalID, filepath.Join(planDir, r.Dir): r.DirID,
	} {
		id, err := s.privateDir(root, name)
		if err != nil || id != want {
			return errors.Join(ErrIntegrity, err)
		}
	}
	return nil
}

func (r record) owned(f *os.File, want fileID, links uint64) error {
	if err := r.disk.Private(f, false); err != nil {
		return errors.Join(ErrBinding, err)
	}
	id, err := r.disk.Identity(f)
	if err != nil || want == (fileID{}) || id != want {
		return errors.Join(ErrIntegrity, err)
	}
	// Several plans may pin the same source or existing target. Never
	// relax the exact count for a writable file or an unlink operation.
	if links != 0 {
		n, err := r.disk.Links(f)
		if err != nil || n != links {
			return errors.Join(ErrIntegrity, err)
		}
	}
	return nil
}

func (s PlanStore) parent(root *os.Root, name string) (fileID, error) {
	if err := plain(filepath.Join(root.Name(), name)); err != nil {
		return fileID{}, err
	}
	parent := filepath.Dir(name)
	for dir := filepath.Dir(parent); dir != "."; dir = filepath.Dir(dir) {
		if _, err := s.privateDir(root, dir); err != nil {
			return fileID{}, err
		}
	}
	return s.privateDir(root, parent)
}

func (r record) pinnedSource(root *os.Root, src *os.File) error {
	s := PlanStore{Disk: r.disk}
	parent, err := s.parent(root, filepath.FromSlash(r.Offer.Source))
	if err != nil || parent != r.ParentID {
		return errors.Join(ErrSource, err)
	}
	pin, err := root.Lstat(filepath.Join(planDir, r.Dir, "source"))
	got, e := src.Stat()
	if err != nil || e != nil || !os.SameFile(pin, got) || !matches(got, r.Offer.Version) {
		return errors.Join(ErrSource, err, e)
	}
	if err = r.owned(src, r.SourceID, 0); err != nil {
		return errors.Join(ErrSource, err)
	}
	return checkRoot(root)
}

func (s PlanStore) syncDir(root *os.Root, name string) error {
	dir, err := root.Open(name)
	if err != nil {
		return err
	}
	return errors.Join(s.Disk.SyncDir(dir), dir.Close())
}
