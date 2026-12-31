package node

import (
	"archive/tar"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"octact/core/internal/protocol"
)

// Only publication is serialized. Network reads and staging never hold this lock.
var publishMu sync.Mutex

type stagedFile struct {
	name, temp, backup string
	info               fs.FileInfo
	size               int64
	mode               fs.FileMode
}
type transferBatch struct {
	root  *os.Root
	files []*stagedFile
	dirs  []string
}

func (b *transferBatch) cleanup() (err error) {
	for _, f := range b.files {
		if f.temp != "" {
			// A failed rename may leave a read-only staged file on Windows.
			st, e := b.root.Lstat(f.temp)
			if os.IsNotExist(e) {
				continue
			}
			if e != nil || !os.SameFile(st, f.info) || b.root.Chmod(f.temp, 0600) != nil || b.root.Remove(f.temp) != nil {
				err = protocol.ErrIO
			}
		}
	}
	for i := len(b.dirs) - 1; i >= 0; i-- {
		if e := b.root.Remove(b.dirs[i]); e != nil && !os.IsNotExist(e) {
			err = protocol.ErrIO
		}
	}
	if b.root.Close() != nil {
		err = protocol.ErrIO
	}
	return err
}

func (b *transferBatch) mkdir(name string, mode fs.FileMode) error {
	if name == "." {
		return nil
	}
	if err := b.mkdir(filepath.Dir(name), 0755); err != nil {
		return err
	}
	st, err := b.root.Lstat(name)
	if os.IsNotExist(err) {
		if err = b.root.Mkdir(name, mode); err == nil {
			b.dirs = append(b.dirs, name)
			return nil
		}
		st, err = b.root.Lstat(name)
	}
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return protocol.ErrIO
	}
	return nil
}

func transferSibling(name string) string {
	return filepath.Join(filepath.Dir(name), ".octact-"+rand.Text())
}

func (b *transferBatch) stage(ctx context.Context, name string, h *tar.Header, r io.Reader) error {
	if err := b.mkdir(filepath.Dir(name), 0755); err != nil {
		return err
	}
	f := &stagedFile{name: name, size: h.Size, temp: transferSibling(name), mode: safeFileMode(h.Mode)}
	out, err := b.root.OpenFile(f.temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return protocol.ErrIO
	}
	f.info, err = out.Stat()
	if err != nil {
		out.Close()
		b.root.Remove(f.temp)
		return protocol.ErrIO
	}
	b.files = append(b.files, f)
	n, err := io.Copy(out, transferReader{ctx: ctx, r: r})
	closeErr := out.Close()
	if ctx.Err() != nil {
		return protocol.ErrCancelled
	}
	if err != nil || closeErr != nil || n != h.Size {
		return protocol.ErrIO
	}
	return nil
}

// The complete archive is checked before the first rename. For a merged tree,
// preserve old files by hard link until the last replacement succeeds.
func (b *transferBatch) publish(ctx context.Context) error { return b.publishChecked(ctx, nil) }
func (b *transferBatch) publishChecked(ctx context.Context, unchanged func() bool) (err error) {
	publishMu.Lock()
	defer publishMu.Unlock()
	if unchanged != nil && !unchanged() {
		return protocol.ErrIO
	}
	committed := 0
	defer func() {
		rollback := err != nil
		for i := len(b.files) - 1; i >= 0; i-- {
			f := b.files[i]
			if rollback && i < committed {
				if st, e := b.root.Lstat(f.name); e != nil || !os.SameFile(st, f.info) {
					// Never remove a replacement belonging to another writer. Leave
					// the backup recoverable if rollback itself is no longer possible.
					err = protocol.ErrIO
					continue
				}
				// On Windows a read-only destination blocks both replacement and
				// removal. Only change the file we just identified as our own.
				if b.root.Chmod(f.name, 0600) != nil {
					err = protocol.ErrIO
					continue
				}
				if f.backup != "" {
					if b.root.Rename(f.backup, f.name) != nil {
						err = protocol.ErrIO
					}
				} else if b.root.Remove(f.name) != nil {
					err = protocol.ErrIO
				}
			} else if f.backup != "" {
				if b.root.Remove(f.backup) != nil {
					err = protocol.ErrIO
				}
			}
		}
	}()
	for _, f := range b.files {
		if ctx.Err() != nil {
			return protocol.ErrCancelled
		}
		st, e := b.root.Lstat(f.temp)
		if e != nil || !os.SameFile(st, f.info) || st.Size() != f.size {
			return protocol.ErrIO
		}
		if b.root.Chmod(f.temp, f.mode) != nil {
			return protocol.ErrIO
		}
		st, e = b.root.Lstat(f.name)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0222 == 0 {
			return protocol.ErrIO
		}
		// A writable directory alone must not bypass the old file's write policy.
		old, e := b.root.OpenFile(f.name, os.O_WRONLY, 0)
		if e != nil {
			return protocol.ErrIO
		}
		current, e := old.Stat()
		if closeErr := old.Close(); e != nil || closeErr != nil || !os.SameFile(current, st) {
			return protocol.ErrIO
		}
		if len(b.files) > 1 {
			bak := transferSibling(f.name)
			if b.root.Link(f.name, bak) != nil {
				return protocol.ErrIO
			}
			f.backup = bak
		}
	}
	for _, f := range b.files {
		if ctx.Err() != nil {
			return protocol.ErrCancelled
		}
		if b.root.Rename(f.temp, f.name) != nil {
			return protocol.ErrIO
		}
		f.temp = ""
		committed++
	}
	b.dirs = nil
	return nil
}

func receiveTar(ctx context.Context, dst string, tree bool, r io.Reader) (stats transferStats, resultErr error) {
	stats = transferStats{IsDir: tree}
	dst = filepath.Clean(dst)
	parent, base := filepath.Dir(dst), filepath.Base(dst)
	if st, err := os.Lstat(dst); err == nil && st.IsDir() {
		parent, base = dst, "."
	}
	if err := os.MkdirAll(parent, 0755); err != nil {
		return stats, protocol.ErrIO
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return stats, protocol.ErrIO
	}
	b := transferBatch{root: root}
	defer func() {
		if err := b.cleanup(); err != nil {
			resultErr = err
		}
	}()
	if tree && b.mkdir(base, 0755) != nil {
		return stats, protocol.ErrIO
	}
	tr := tar.NewReader(r)
	digest := sha256.New()
	seen := map[string]bool{}
	for {
		if ctx.Err() != nil {
			return stats, protocol.ErrCancelled
		}
		hdr, err := tr.Next()
		if err != nil {
			return stats, protocol.ErrIO
		}
		if isTarCompleteMarker(hdr) {
			if !tree && stats.Files != 1 {
				return stats, protocol.ErrIO
			}
			if sum, ok := hdr.PAXRecords[transferDigest]; ok && sum != hex.EncodeToString(digest.Sum(nil)) {
				return stats, protocol.ErrIO
			}
			if !completeFooter(r) {
				return stats, protocol.ErrIO
			}
			return stats, b.publish(ctx)
		}
		if !tree && (stats.Files != 0 || hdr.Typeflag != tar.TypeReg) {
			return stats, protocol.ErrIO
		}
		name := base
		if tree || base == "." {
			rel, err := safeRelPath(hdr.Name)
			if err != nil || !filepath.IsLocal(rel) {
				return stats, protocol.ErrParams
			}
			if !tree {
				rel = filepath.Base(rel)
			}
			name = filepath.Join(base, rel)
		}
		if seen[name] {
			return stats, protocol.ErrParams
		}
		seen[name] = true
		if hdr.Typeflag == tar.TypeDir {
			if err := b.mkdir(name, safeDirMode(hdr.Mode)); err != nil {
				return stats, err
			}
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return stats, protocol.ErrIO
		}
		if err := b.stage(ctx, name, hdr, io.TeeReader(tr, digest)); err != nil {
			return stats, err
		}
		stats.Files++
		stats.Bytes += hdr.Size
	}
}

// archive/tar also reports EOF at an absent footer. Require both zero
// records and the transport's EOF, including HTTP chunk termination.
func completeFooter(r io.Reader) bool {
	var footer [1024]byte
	if _, err := io.ReadFull(r, footer[:]); err != nil || footer != [1024]byte{} {
		return false
	}
	n, err := io.CopyN(io.Discard, r, 1)
	return n == 0 && errors.Is(err, io.EOF)
}

type transferReader struct {
	ctx context.Context
	r   io.Reader
}

func (r transferReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
