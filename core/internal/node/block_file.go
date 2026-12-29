package node

import (
	"archive/tar"
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"octact/core/internal/protocol"
)

const blockSize = 256 << 10
const maxBlocks = 32768
const blockTTL = 2 * time.Minute

type filePlan struct {
	Name  string
	Size  int64
	Mode  int64
	SHA   string
	Chunk int
}

func (p filePlan) chunk() int64 {
	if p.Chunk == 64<<10 {
		return 64 << 10
	}
	return blockSize
}

func (p filePlan) count() int { return int((p.Size + p.chunk() - 1) / p.chunk()) }

func (p filePlan) valid() bool {
	if p.Chunk != 0 && p.Chunk != 64<<10 || p.Size <= 0 || p.Size > blockSize*maxBlocks || len(p.SHA) != 64 || p.Name == "" || !filepath.IsLocal(p.Name) || filepath.Base(p.Name) != p.Name || p.Name == "." {
		return false
	}
	_, err := hex.DecodeString(p.SHA)
	return err == nil
}

func fileHash(ctx context.Context, f *os.File, size int64) (string, error) {
	h := sha256.New()
	n, err := io.Copy(h, transferReader{ctx: ctx, r: io.NewSectionReader(f, 0, size)})
	if err != nil || n != size {
		return "", protocol.ErrIO
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func planSource(ctx context.Context, path string) (*os.File, filePlan, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, filePlan{}, protocol.ErrIO
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > blockSize*maxBlocks {
		f.Close()
		return nil, filePlan{}, protocol.ErrParams
	}
	sum, err := fileHash(ctx, f, st.Size())
	if err != nil {
		f.Close()
		return nil, filePlan{}, err
	}
	return f, filePlan{filepath.Base(path), st.Size(), int64(st.Mode().Perm()), sum, 0}, nil
}

// blockFile never writes to the destination. Publication uses the same
// preflight, read-only checks and atomic rename as legacy archives.
type blockFile struct {
	plan     filePlan
	batch    *transferBatch
	file     *os.File
	previous os.FileInfo
	seen     []bool
}

func createBlockFile(ctx context.Context, path string, plan filePlan) (*blockFile, error) {
	if !plan.valid() || path == "" {
		return nil, protocol.ErrParams
	}
	path = filepath.Clean(path)
	if st, e := os.Lstat(path); e == nil && st.IsDir() {
		path = filepath.Join(path, plan.Name)
	}
	dir, name := filepath.Dir(path), filepath.Base(path)
	if !filepath.IsLocal(name) || name == "." || os.MkdirAll(dir, 0755) != nil {
		return nil, protocol.ErrIO
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, protocol.ErrIO
	}
	b := &transferBatch{root: root}
	prev, err := root.Lstat(name)
	if err != nil && !os.IsNotExist(err) || prev != nil && (!prev.Mode().IsRegular() || prev.Mode().Perm()&0222 == 0) {
		root.Close()
		return nil, protocol.ErrIO
	}
	if err = b.stage(ctx, name, &tar.Header{Mode: plan.Mode}, bytes.NewReader(nil)); err != nil {
		b.cleanup()
		return nil, err
	}
	staged := b.files[0]
	staged.size = plan.Size
	f, err := root.OpenFile(staged.temp, os.O_RDWR, 0)
	if err != nil {
		b.cleanup()
		return nil, protocol.ErrIO
	}
	st, err := f.Stat()
	if err != nil || !os.SameFile(st, staged.info) {
		f.Close()
		b.cleanup()
		return nil, protocol.ErrIO
	}
	return &blockFile{plan, b, f, prev, make([]bool, plan.count())}, nil
}

func (b *blockFile) close() error {
	if b.file != nil {
		b.file.Close()
		b.file = nil
	}
	return b.batch.cleanup()
}

func (b *blockFile) write(i int, p []byte) error {
	if i < 0 || i >= len(b.seen) || int64(len(p)) != min(b.plan.chunk(), b.plan.Size-int64(i)*b.plan.chunk()) {
		return protocol.ErrParams
	}
	if b.seen[i] {
		return nil
	}
	if _, err := b.file.WriteAt(p, int64(i)*b.plan.chunk()); err != nil {
		return protocol.ErrIO
	}
	b.seen[i] = true
	return nil
}

func (b *blockFile) commit(ctx context.Context) error {
	for _, ok := range b.seen {
		if !ok {
			return protocol.ErrIO
		}
	}
	sum, err := fileHash(ctx, b.file, b.plan.Size)
	if err != nil || sum != b.plan.SHA || b.file.Sync() != nil {
		return protocol.ErrIO
	}
	if b.file.Close() != nil {
		return protocol.ErrIO
	}
	b.file = nil
	return b.batch.publishChecked(ctx, func() bool {
		st, e := b.batch.root.Lstat(b.batch.files[0].name)
		if b.previous == nil {
			return os.IsNotExist(e)
		}
		return e == nil && os.SameFile(b.previous, st) && st.Size() == b.previous.Size() && st.ModTime() == b.previous.ModTime()
	})
}

// Bound both input and output, including the worst-case expansion of a
// single compressed block. Sample text before allocating a compressor.
var compressors = sync.Pool{New: func() any { w, _ := flate.NewWriter(io.Discard, 2); return w }}

func encodeBlock(raw []byte) ([]byte, bool) {
	if len(raw) < 4096 {
		return raw, false
	}
	// Sample the body and tail as well: ZIP headers and log prefixes
	// are poor proxies for the entropy of a complete block. A broad
	// alphabet alone does not rule out a repeated binary pattern.
	noisy := 0
	for _, off := range []int{0, (len(raw) - 1024) / 2, len(raw) - 1024} {
		sample := raw[off : off+1024]
		var used [256]bool
		var pairs [1024]bool
		symbols, distinct := 0, 0
		for i, b := range sample {
			if !used[b] {
				used[b] = true
				symbols++
			}
			if i > 0 {
				pair := (int(sample[i-1])*251 + int(b)) & 1023
				if !pairs[pair] {
					pairs[pair] = true
					distinct++
				}
			}
		}
		if symbols > 230 && distinct > 550 {
			noisy++
		}
	}
	if noisy >= 2 {
		return raw, false
	}
	var buf bytes.Buffer
	w := compressors.Get().(*flate.Writer)
	w.Reset(&buf)
	_, _ = w.Write(raw)
	_ = w.Close()
	w.Reset(io.Discard)
	compressors.Put(w)
	if buf.Len()*10 >= len(raw)*9 || buf.Len()*1024 < len(raw) {
		return raw, false
	}
	return buf.Bytes(), true
}

func decodeBlock(r io.Reader, z bool, sum string) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, blockSize+1))
	if err != nil || len(b) == 0 || len(b) > blockSize {
		return nil, protocol.ErrIO
	}
	if z {
		in := bytes.NewReader(b)
		d := flate.NewReader(in)
		limit := min(blockSize, len(b)*1024)
		b, err = io.ReadAll(io.LimitReader(d, int64(limit)+1))
		if d.Close() != nil || err != nil || len(b) > limit || in.Len() != 0 {
			return nil, protocol.ErrIO
		}
	}
	if blockHash(b) != sum {
		return nil, protocol.ErrIO
	}
	return b, nil
}

func blockHash(p []byte) string { sum := sha256.Sum256(p); return hex.EncodeToString(sum[:]) }

func readBlock(f *os.File, p filePlan, i int) ([]byte, error) {
	if i < 0 || i >= p.count() {
		return nil, protocol.ErrParams
	}
	off := int64(i) * p.chunk()
	buf := make([]byte, min(p.chunk(), p.Size-off))
	if _, e := f.ReadAt(buf, off); e != nil {
		return nil, protocol.ErrIO
	}
	return buf, nil
}
