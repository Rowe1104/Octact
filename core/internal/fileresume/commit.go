package fileresume

import (
	"context"
	"errors"
	"os"
	"sync"
)

type publication struct {
	path string
	info os.FileInfo
	done chan struct{}
}

var (
	publishMu  sync.Mutex
	publishing = make(map[*publication]struct{})
)

// Serialize replacement and intent recovery by name and existing file
// identity. Only the registry is locked globally. After waiting, always
// look up the current identity again. Link guards an absent destination.
func (t *task) withTarget(ctx context.Context, fn func(context.Context) error) error {
	p := &publication{path: t.req.Target, done: make(chan struct{})}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := t.root.Lstat(t.target)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		p.info = info
		var wait <-chan struct{}
		publishMu.Lock()
		for other := range publishing {
			if p.path == other.path || p.info != nil && other.info != nil && os.SameFile(p.info, other.info) {
				wait = other.done
				break
			}
		}
		if wait == nil {
			publishing[p] = struct{}{}
			publishMu.Unlock()
			defer func() {
				publishMu.Lock()
				delete(publishing, p)
				publishMu.Unlock()
				close(p.done)
			}()
			return fn(ctx)
		}
		publishMu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (t *task) distinctTarget(target os.FileInfo) error {
	src, err := os.Lstat(t.req.Source)
	if err != nil || !src.Mode().IsRegular() {
		return errors.Join(ErrSource, err)
	}
	if os.SameFile(src, target) {
		return ErrTarget
	}
	return nil
}

func (t *task) captureTarget(ctx context.Context) error {
	st, err := t.root.Lstat(t.target)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !t.req.Replace || !st.Mode().IsRegular() || st.Mode().Perm()&0222 == 0 {
		return ErrTarget
	}
	if err := t.distinctTarget(st); err != nil {
		return err
	}
	if err := t.root.Link(t.target, t.path("previous")); err != nil {
		return err
	}
	f, err := t.file(t.target, os.O_RDWR)
	if err != nil {
		return err
	}
	defer f.Close()
	v, err := fingerprint(ctx, f, nil)
	if err != nil {
		return err
	}
	t.Previous = &v
	return t.sameTarget()
}

func (t *task) sameTarget() error {
	st, err := t.root.Lstat(t.target)
	if t.Previous == nil && os.IsNotExist(err) {
		return nil
	}
	if err != nil || t.Previous == nil || !matches(st, *t.Previous) || st.Mode().Perm()&0222 == 0 {
		return errors.Join(ErrTarget, err)
	}
	pin, err := t.root.Lstat(t.path("previous"))
	if err != nil || !os.SameFile(pin, st) {
		return errors.Join(ErrTarget, err)
	}
	return t.distinctTarget(st)
}

func (t *task) checkTarget(ctx context.Context) error {
	if err := t.sameTarget(); err != nil || t.Previous == nil {
		return err
	}
	f, err := t.file(t.target, os.O_RDWR)
	if err != nil {
		return err
	}
	defer f.Close()
	v, err := fingerprint(ctx, f, nil)
	if err != nil {
		return err
	}
	if v != *t.Previous {
		return ErrTarget
	}
	return t.sameTarget()
}

func (t *task) prepare(ctx context.Context) error {
	if t.Phase != Receiving || t.Confirmed != t.Source.Size {
		return ErrState
	}
	src, err := t.source()
	if err != nil {
		return err
	}
	defer src.Close()
	data, err := t.stage(t.path("data"), os.O_RDWR)
	if err != nil {
		return err
	}
	defer data.Close()
	v, err := fingerprint(ctx, data, nil)
	if err != nil {
		return err
	}
	if v.Size != t.Source.Size || v.SHA256 != t.Source.SHA256 {
		return ErrIntegrity
	}
	if err := data.Sync(); err != nil {
		return err
	}
	source, err := fingerprint(ctx, src, nil)
	if err != nil {
		return err
	}
	if source != t.Source {
		return ErrSource
	}
	if err := t.checkTarget(ctx); err != nil {
		return err
	}
	if err := t.checkSource(src); err != nil {
		return err
	}
	st, err := t.root.Lstat(t.path("data"))
	pin, linkErr := t.root.Lstat(t.path("pin"))
	if err != nil || linkErr != nil || !os.SameFile(st, pin) || !matches(st, v) {
		return errors.Join(ErrIntegrity, err, linkErr)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	t.Staged = v.Modified
	t.Phase = intent
	return t.save()
}

func (t *task) install() error {
	f, err := t.stage(t.path("data"), os.O_RDONLY)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := t.sameTarget(); err != nil {
		return err
	}
	if t.Previous == nil {
		return t.root.Link(t.path("data"), t.target)
	}
	return t.root.Rename(t.path("data"), t.target)
}

func (t *task) receipt() error {
	t.Phase = Committed
	if err := t.save(); err != nil {
		return errors.Join(ErrUnknown, err)
	}
	return t.cleanup()
}

// Commit publishes once. Past the intent boundary, even a failed installation
// is conservatively left for Query. Never infer non-delivery from a timeout.
func (r Request) Commit(ctx context.Context) error {
	return r.run(ctx, false, func(t *task) error {
		return t.withTarget(ctx, t.commit)
	})
}

func (t *task) commit(ctx context.Context) error {
	if err := t.prepare(ctx); err != nil {
		return err
	}
	if err := t.install(); err != nil {
		return errors.Join(ErrUnknown, err)
	}
	return t.receipt()
}

func (t *task) recover(ctx context.Context) error {
	f, err := t.stage(t.target, os.O_RDONLY)
	if err != nil {
		return err
	}
	v, err := fingerprint(ctx, f, nil)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if v.Size != t.Source.Size || v.SHA256 != t.Source.SHA256 {
		return ErrIntegrity
	}
	return t.receipt()
}
