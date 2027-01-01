//go:build octact_native

package fileresume

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
)

const (
	BlockSize  = blockSize
	PageBlocks = 1024
	sliceSize  = 64 << 10
	pageBytes  = PageBlocks * sha256.Size
)

// FileVersion uses the same size, UTC timestamp and content hash as the
// resume checkpoint.
type FileVersion = version

// Offer is the sender's immutable proposal. Manifest is the SHA-256 of
// the concatenated block digests, excluding page checksums.
type Offer struct {
	ID [16]byte
	Binding
	Files
	Version  FileVersion
	Manifest [32]byte
}

func ceil(n, unit int64) int64 {
	if n <= 0 {
		return 0
	}
	return 1 + (n-1)/unit
}

func (o Offer) Blocks() int64 { return ceil(o.Version.Size, BlockSize) }
func (o Offer) Pages() int64  { return ceil(o.Blocks(), PageBlocks) }

// Block returns a source byte range, including a possible short tail.
func (o Offer) Block(index int64) (offset, length int64, err error) {
	if index < 0 || index >= o.Blocks() {
		return 0, 0, ErrBinding
	}
	// index <= (size-1)/BlockSize, so even MaxInt64 is safe.
	offset = index * BlockSize
	return offset, min(BlockSize, o.Version.Size-offset), nil
}

// Pages are zero-based and contain raw, consecutive 32-byte digests.
type PageSource func(ctx context.Context, index int64) ([]byte, error)

func (o Offer) pageSize(index int64) (int, error) {
	if index < 0 || index >= o.Pages() {
		return 0, ErrBinding
	}
	return int(min(PageBlocks, o.Blocks()-index*PageBlocks)) * sha256.Size, nil
}

// Store a page checksum bound to its position and task. Offset arithmetic
// is bounded by ceil(MaxInt64/1MiB)*32 plus one checksum per 1024 blocks.
func pageSum(id [16]byte, index int64, data []byte) [32]byte {
	var header [24]byte
	copy(header[:], id[:])
	binary.BigEndian.PutUint64(header[16:], uint64(index))
	h := sha256.New()
	h.Write(header[:])
	h.Write(data)
	return [32]byte(h.Sum(nil))
}

func (o Offer) readPage(f *os.File, index int64, buf []byte) ([]byte, error) {
	n, err := o.pageSize(index)
	if err != nil {
		return nil, err
	}
	if _, err := f.ReadAt(buf[:n+sha256.Size], index*(pageBytes+sha256.Size)); err != nil {
		return nil, errors.Join(ErrIntegrity, err)
	}
	if pageSum(o.ID, index, buf[:n]) != [32]byte(buf[n:]) {
		return nil, ErrIntegrity
	}
	return buf[:n:n], nil
}

func (o Offer) verifyManifest(ctx context.Context, f *os.File) error {
	h := sha256.New()
	buf := make([]byte, pageBytes+sha256.Size)
	for i := int64(0); i < o.Pages(); i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		p, err := o.readPage(f, i, buf)
		if err != nil {
			return err
		}
		h.Write(p)
	}
	if [32]byte(h.Sum(nil)) != o.Manifest {
		return ErrIntegrity
	}
	return nil
}

// Consume exactly one bounded page at a time, both during prehash and
// import. A receiver never allocates buffers based on a peer's claimed size.
func (o Offer) writeManifest(ctx context.Context, w io.Writer, next PageSource) ([32]byte, error) {
	h := sha256.New()
	for i := int64(0); i < o.Pages(); i++ {
		if err := ctx.Err(); err != nil {
			return [32]byte{}, err
		}
		if next == nil {
			return [32]byte{}, ErrBinding
		}
		data, err := next(ctx, i)
		if err != nil {
			return [32]byte{}, err
		}
		n, _ := o.pageSize(i)
		if len(data) != n {
			return [32]byte{}, ErrIntegrity
		}
		h.Write(data)
		sum := pageSum(o.ID, i, data)
		for _, p := range [][]byte{data, sum[:]} {
			nn, err := w.Write(p)
			if err != nil {
				return [32]byte{}, err
			}
			if nn != len(p) {
				return [32]byte{}, io.ErrShortWrite
			}
		}
	}
	return [32]byte(h.Sum(nil)), ctx.Err()
}

func (o *Offer) prehash(ctx context.Context, src *os.File, w io.Writer) error {
	info, err := src.Stat()
	if err != nil {
		return err
	}
	o.Version = version{Size: info.Size(), Modified: info.ModTime().UTC()}
	whole, block := sha256.New(), sha256.New()
	buf, page := make([]byte, sliceSize), make([]byte, 0, pageBytes)
	o.Manifest, err = o.writeManifest(ctx, w, func(ctx context.Context, index int64) ([]byte, error) {
		page = page[:0]
		for i := index * PageBlocks; i < min(o.Blocks(), (index+1)*PageBlocks); i++ {
			offset, left, _ := o.Block(i)
			block.Reset()
			for left > 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				b := buf[:min(sliceSize, left)]
				if _, err := src.ReadAt(b, offset); err != nil {
					return nil, errors.Join(ErrSource, err)
				}
				whole.Write(b)
				block.Write(b)
				offset += int64(len(b))
				left -= int64(len(b))
			}
			page = block.Sum(page)
		}
		return page, nil
	})
	if err != nil {
		return err
	}
	o.Version.SHA256 = [32]byte(whole.Sum(nil))
	return nil
}
