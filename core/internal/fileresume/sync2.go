//go:build octact_native

package fileresume

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Plan persists a random ID, the complete offer and a paged manifest before
// the sender can advertise the ID. It never writes the destination.
func (s PlanStore) Plan(ctx context.Context, b Binding, files Files) (PlanStatus, error) {
	if !b.valid() || !nameOK(files.Source) || !nameOK(files.Target) {
		return PlanStatus{}, ErrBinding
	}
	if err := ctx.Err(); err != nil {
		return PlanStatus{}, err
	}
	root, err := s.root(true)
	if err != nil {
		return PlanStatus{}, err
	}
	defer root.Close()
	o := Offer{Binding: b, Files: files}
	rand.Read(o.ID[:])
	r := record{PlanStatus: PlanStatus{Phase: Planned, Offer: o}}
	return s.stage(ctx, root, r, func(t *staging, r *record) error {
		t.req.Source = filepath.Join(s.Root, filepath.FromSlash(files.Source))
		src, err := t.source()
		if err != nil {
			return err
		}
		defer src.Close()
		f, err := t.newFile("pages")
		if err != nil {
			return err
		}
		start := time.Now()
		err = r.Offer.prehash(ctx, src, f)
		r.Prehash = time.Since(start)
		if err = finish(f, err); err != nil {
			return err
		}
		return r.checkSource(ctx, t.root, src)
	})
}

// Open checks the authenticated binding and imports a manifest at the
// receiver. Exact retries fetch no pages. The receiver need not have access
// to the sender's filesystem.
func (s PlanStore) Open(ctx context.Context, b Binding, o Offer, next PageSource) (PlanStatus, error) {
	if err := ctx.Err(); err != nil {
		return PlanStatus{}, err
	}
	if b != o.Binding || !o.valid() {
		return PlanStatus{}, ErrBinding
	}
	root, err := s.root(true)
	if err != nil {
		return PlanStatus{}, err
	}
	defer root.Close()
	r := record{PlanStatus: PlanStatus{Phase: Opened, Offer: o}}
	existing, err := scanRecords(ctx, root, b, o.ID, &r)
	if err == nil {
		return s.verify(ctx, root, existing)
	}
	if !errors.Is(err, ErrNoPlan) {
		return PlanStatus{}, err
	}
	return s.stage(ctx, root, r, func(t *staging, r *record) error {
		if err := s.target(ctx, t.root, r, t); err != nil {
			return err
		}
		f, err := t.newFile("pages")
		if err != nil {
			return err
		}
		got, err := o.writeManifest(ctx, f, next)
		if err == nil && got != o.Manifest {
			err = ErrIntegrity
		}
		if err = finish(f, err); err != nil {
			return err
		}
		return s.target(ctx, t.root, r, nil)
	})
}

// Query requires a fresh authenticated binding. It rechecks disk contents,
// source version (sender) or target precondition (receiver), without replay.
func (s PlanStore) Query(ctx context.Context, b Binding, id [16]byte) (PlanStatus, error) {
	if !b.valid() || id == [16]byte{} {
		return PlanStatus{}, ErrBinding
	}
	root, err := s.root(false)
	if err != nil {
		return PlanStatus{}, err
	}
	defer root.Close()
	r, err := scanRecords(ctx, root, b, id, nil)
	if err != nil {
		return PlanStatus{}, err
	}
	return s.verify(ctx, root, r)
}

// Page reads one checksummed page for a previously queried task. It does
// not rehash the whole file per page or authorize sending payload bytes.
func (s PlanStore) Page(ctx context.Context, b Binding, id [16]byte, index int64) ([]byte, error) {
	if !b.valid() || id == [16]byte{} || index < 0 {
		return nil, ErrBinding
	}
	root, err := s.root(false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	r, err := scanRecords(ctx, root, b, id, nil)
	if err != nil {
		return nil, err
	}
	if r.Phase == Planned {
		name := filepath.Join(root.Name(), filepath.FromSlash(r.Offer.Source))
		if err := plain(name); err != nil {
			return nil, err
		}
		st, err := os.Lstat(name)
		if err != nil || !matches(st, r.Offer.Version) {
			return nil, errors.Join(ErrSource, err)
		}
	}
	f, err := r.pages(root)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return r.Offer.readPage(f, index, make([]byte, pageBytes+32))
}

func (r record) verifyPages(ctx context.Context, root *os.Root) error {
	f, err := r.pages(root)
	if err != nil {
		return err
	}
	return errors.Join(r.Offer.verifyManifest(ctx, f), f.Close())
}

func (s PlanStore) verify(ctx context.Context, root *os.Root, r record) (PlanStatus, error) {
	if err := r.verifyPages(ctx, root); err != nil {
		return PlanStatus{}, err
	}
	if r.Phase == Planned {
		t := task{req: Request{Source: filepath.Join(root.Name(), filepath.FromSlash(r.Offer.Source))}}
		src, err := t.source()
		if err != nil {
			return PlanStatus{}, err
		}
		defer src.Close()
		if err := r.checkSource(ctx, root, src); err != nil {
			return PlanStatus{}, err
		}
	} else if err := s.target(ctx, root, &r, nil); err != nil {
		return PlanStatus{}, err
	}
	return r.PlanStatus, nil
}

// A second pass catches content changes hidden by a restored timestamp.
// P0's descriptor and path checks also reject replacement during a pass.
func (r record) checkSource(ctx context.Context, root *os.Root, src *os.File) error {
	t := task{req: Request{Source: filepath.Join(root.Name(), filepath.FromSlash(r.Offer.Source))}}
	t.Source = r.Offer.Version
	if err := t.checkSource(src); err != nil {
		return err
	}
	v, err := fingerprint(ctx, src, nil)
	if err != nil || v != t.Source {
		return errors.Join(ErrSource, err)
	}
	return t.checkSource(src)
}

// Pin an existing destination under a private name without touching its
// contents. Later calls check both inode identity and the complete version.
func (s PlanStore) target(ctx context.Context, root *os.Root, r *record, capture *staging) error {
	name := filepath.FromSlash(r.Offer.Target)
	if err := plain(filepath.Join(root.Name(), name)); err != nil {
		return err
	}
	st, err := root.Lstat(name)
	if os.IsNotExist(err) && r.Previous == nil {
		return nil
	}
	if err != nil || !r.Offer.Replace || !st.Mode().IsRegular() || st.Mode().Perm()&0222 == 0 {
		return errors.Join(ErrTarget, err)
	}
	// Conservative local alias check for colocated fixtures.
	if s.LocalSourceRoot != "" {
		source := filepath.Join(s.LocalSourceRoot, filepath.FromSlash(r.Offer.Source))
		if err := plain(source); err != nil {
			return err
		}
		src, err := os.Lstat(source)
		if err != nil || !matches(src, r.Offer.Version) {
			return errors.Join(ErrSource, err)
		}
		if os.SameFile(src, st) {
			return ErrTarget
		}
	}
	pin := filepath.Join(planDir, r.Dir, "previous")
	if capture != nil {
		if err := root.Link(name, pin); err != nil {
			return err
		}
		capture.owned["previous"] = st
	} else if r.Previous == nil {
		return ErrTarget
	}
	previous, err := root.Lstat(pin)
	if err != nil || !os.SameFile(st, previous) {
		return errors.Join(ErrTarget, err)
	}
	f, err := (&task{root: root}).file(name, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer f.Close()
	v, err := fingerprint(ctx, f, nil)
	if err != nil {
		return err
	}
	current, err := root.Lstat(name)
	if err != nil || !os.SameFile(current, previous) || !matches(current, v) {
		return errors.Join(ErrTarget, err)
	}
	if capture != nil {
		r.Previous = &v
	} else if *r.Previous != v {
		return ErrTarget
	}
	return nil
}
