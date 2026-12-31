package fileresume

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
)

const blockSize = 1 << 20

func matches(s os.FileInfo, v version) bool {
	return s.Mode().IsRegular() && s.Size() == v.Size && s.ModTime().Equal(v.Modified)
}

// Stream one digest per block to disk while computing the whole-file hash.
func fingerprint(ctx context.Context, f *os.File, manifest io.Writer) (version, error) {
	st, err := f.Stat()
	if err != nil {
		return version{}, err
	}
	v := version{Size: st.Size(), Modified: st.ModTime().UTC()}
	h := sha256.New()
	buf := make([]byte, min(blockSize, v.Size))
	for off := int64(0); off < v.Size; {
		if err := ctx.Err(); err != nil {
			return version{}, err
		}
		b := buf[:min(blockSize, v.Size-off)]
		if _, err := f.ReadAt(b, off); err != nil {
			return version{}, err
		}
		h.Write(b)
		if manifest != nil {
			sum := sha256.Sum256(b)
			if _, err := manifest.Write(sum[:]); err != nil {
				return version{}, err
			}
		}
		off += int64(len(b))
	}
	copy(v.SHA256[:], h.Sum(nil))
	st, err = f.Stat()
	if err != nil || !matches(st, v) {
		return version{}, errors.Join(ErrIntegrity, err)
	}
	return v, nil
}

func (t *task) source() (*os.File, error) {
	if err := plain(t.req.Source); err != nil {
		return nil, err
	}
	st, err := os.Lstat(t.req.Source)
	if err != nil || !st.Mode().IsRegular() {
		return nil, errors.Join(ErrSource, err)
	}
	f, err := os.Open(t.req.Source)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) {
		f.Close()
		return nil, errors.Join(ErrSource, err)
	}
	return f, nil
}

func (t *task) checkSource(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	current, err := os.Lstat(t.req.Source)
	if err != nil || !os.SameFile(info, current) || !matches(current, t.Source) {
		return errors.Join(ErrSource, err)
	}
	return nil
}

// Start creates a fresh task. An existing ID must be queried, never reset.
func (r Request) Start(ctx context.Context) error {
	return r.run(ctx, true, func(t *task) error {
		src, err := t.source()
		if err != nil {
			return err
		}
		defer src.Close()
		if err := t.captureTarget(ctx); err != nil {
			return err
		}
		manifest, err := t.newFile("manifest")
		if err != nil {
			return err
		}
		h := sha256.New()
		t.Source, err = fingerprint(ctx, src, io.MultiWriter(manifest, h))
		if err == nil {
			err = manifest.Sync()
		}
		if err = errors.Join(err, manifest.Close()); err != nil {
			return err
		}
		copy(t.Manifest[:], h.Sum(nil))
		if err := t.checkSource(src); err != nil {
			return err
		}
		data, err := t.newFile("data")
		if err != nil {
			return err
		}
		if err = errors.Join(data.Sync(), data.Close()); err != nil {
			return err
		}
		// Retain an independent name for the inode across publication.
		if err = t.root.Link(t.path("data"), t.path("pin")); err != nil {
			return err
		}
		return t.save()
	})
}

func (t *task) stage(name string, flags int) (*os.File, error) {
	f, err := t.file(name, flags)
	if err != nil {
		return nil, err
	}
	pin, err := t.root.Lstat(t.path("pin"))
	st, statErr := f.Stat()
	if err != nil || statErr != nil || !os.SameFile(pin, st) || st.Size() > t.Source.Size ||
		(t.Phase == intent && (st.Size() != t.Source.Size || !st.ModTime().Equal(t.Staged))) {
		f.Close()
		return nil, errors.Join(ErrIntegrity, err, statErr)
	}
	return f, nil
}

func (t *task) manifest(ctx context.Context) (*os.File, error) {
	f, err := t.file(t.path("manifest"), os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	// Round up without adding to a potentially maximal signed file size.
	blocks := t.Source.Size / blockSize
	if t.Source.Size%blockSize != 0 {
		blocks++
	}
	st, err := f.Stat()
	if err != nil || st.Size() != blocks*sha256.Size {
		f.Close()
		return nil, errors.Join(ErrIntegrity, err)
	}
	v, err := fingerprint(ctx, f, nil)
	if err != nil || v.SHA256 != t.Manifest {
		f.Close()
		return nil, errors.Join(ErrIntegrity, err)
	}
	return f, nil
}

// Query rechecks every acknowledged block. After a lost final response this
// is the only recovery operation. It never repeats publication.
func (r Request) Query(ctx context.Context) (Status, error) {
	var s Status
	err := r.run(ctx, false, func(t *task) error {
		if t.Phase == intent {
			if err := t.withTarget(ctx, t.recover); err != nil {
				return errors.Join(ErrUnknown, err)
			}
		}
		s = Status{Phase: t.Phase, Size: t.Source.Size, SHA256: t.Source.SHA256, FirstMissing: -1}
		if t.Phase == Receiving {
			_, err := t.scan(ctx, &s, 0)
			return err
		}
		return nil
	})
	if err != nil {
		return Status{}, err
	}
	return s, nil
}

// Copy fills at most maxBlocks missing blocks in offset order. On error,
// query before resuming. Only a successful checkpoint acknowledges data.
func (r Request) Copy(ctx context.Context, maxBlocks int64) (int64, error) {
	if maxBlocks <= 0 {
		return 0, ErrState
	}
	var copied int64
	err := r.run(ctx, false, func(t *task) error {
		if t.Phase != Receiving {
			return ErrState
		}
		var err error
		copied, err = t.scan(ctx, nil, maxBlocks)
		return err
	})
	return copied, err
}

func (t *task) scan(ctx context.Context, query *Status, limit int64) (copied int64, err error) {
	if err := t.checkTarget(ctx); err != nil {
		return 0, err
	}
	src, err := t.source()
	if err != nil {
		return 0, err
	}
	defer src.Close()
	if err := t.checkSource(src); err != nil {
		return 0, err
	}
	m, err := t.manifest(ctx)
	if err != nil {
		return 0, err
	}
	defer m.Close()
	data, err := t.stage(t.path("data"), os.O_RDWR)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, data.Close()) }()
	buf := make([]byte, min(blockSize, t.Source.Size))
	var pending int64
	for off := int64(0); off < t.Source.Size; {
		if err := ctx.Err(); err != nil {
			return copied, err
		}
		if query != nil && off >= t.Confirmed {
			if query.FirstMissing < 0 {
				query.FirstMissing = off
			}
			query.MissingBytes += t.Source.Size - off
			break
		}
		b := buf[:min(blockSize, t.Source.Size-off)]
		var want [32]byte
		if _, err := io.ReadFull(m, want[:]); err != nil {
			return copied, err
		}
		valid := false
		if off < t.Confirmed {
			_, err := data.ReadAt(b, off)
			if err != nil && err != io.EOF {
				return copied, err
			}
			valid = err == nil && sha256.Sum256(b) == want
		}
		end := off + int64(len(b))
		if !valid {
			if query != nil {
				if query.FirstMissing < 0 {
					query.FirstMissing = off
				}
				query.MissingBytes += int64(len(b))
			} else {
				if _, err := src.ReadAt(b, off); err != nil {
					return copied, errors.Join(ErrSource, err)
				}
				if sha256.Sum256(b) != want {
					return copied, ErrSource
				}
				if _, err := data.WriteAt(b, off); err != nil {
					return copied, err
				}
				pending += int64(len(b))
				limit--
			}
		}
		off = end
		if pending > 0 && (pending >= 8<<20 || limit == 0 || off == t.Source.Size) {
			if err := t.checkSource(src); err != nil {
				return copied, err
			}
			if err := data.Sync(); err != nil {
				return copied, err
			}
			t.Confirmed = max(t.Confirmed, off)
			if err := t.save(); err != nil {
				return copied, err
			}
			copied += pending
			pending = 0
			if limit == 0 {
				break
			}
		}
	}
	return copied, t.checkSource(src)
}
