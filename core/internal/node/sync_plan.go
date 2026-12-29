package node

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"octact/core/internal/protocol"
)

// The ordering is part of the protocol. A chunk is identified on the wire by
// its first occurrence, never by an arbitrary path supplied to the part API.
const (
	pieceSize    = 64 << 10
	maxSyncBytes = 8 << 30
	maxPieces    = 1 << 17
	maxEntries   = 16384
	maxManifest  = 12 << 20
)

type syncEntry struct {
	Name   string
	Dir    bool
	Size   int64
	Mode   int64
	SHA    string
	Hashes []byte // packed, 32 bytes per piece
}
type manifest struct {
	Tree    bool
	Entries []syncEntry
}
type piece struct {
	entry  int
	offset int64
	size   int
	hash   string
}
type syncPlan struct {
	manifest
	root   *os.Root
	pieces []piece
	index  map[string]int
	stats  transferStats
}

func cleanEntry(s string) bool {
	return len(s) <= 4096 && utf8.ValidString(s) && !strings.ContainsAny(s, "\\:\x00\ufffd") && fs.ValidPath(s) && s != "." && filepath.IsLocal(filepath.FromSlash(s)) && strings.Count(s, "/") < 128
}
func compilePlan(m manifest) (*syncPlan, error) {
	if len(m.Entries) > maxEntries || !m.Tree && len(m.Entries) != 1 {
		return nil, protocol.ErrParams
	}
	p := &syncPlan{manifest: m, index: map[string]int{}}
	p.stats.IsDir = m.Tree
	seen := map[string]bool{".": true}
	count, names := 0, 0
	for i, v := range m.Entries {
		names += len(v.Name)
		if !cleanEntry(v.Name) || names > 2<<20 || v.Mode < 0 || v.Mode > 0777 {
			return nil, protocol.ErrParams
		}
		key := strings.ToLower(filepath.FromSlash(v.Name))
		if _, ok := seen[key]; ok || !seen[filepath.Dir(key)] {
			return nil, protocol.ErrParams
		}
		seen[key] = v.Dir
		if v.Dir {
			if !m.Tree || v.Size != 0 || v.SHA != "" || len(v.Hashes) > 0 {
				return nil, protocol.ErrParams
			}
			continue
		}
		if !m.Tree && strings.Contains(v.Name, "/") || v.Size < 0 || v.Size > maxSyncBytes-p.stats.Bytes || len(v.SHA) != 64 {
			return nil, protocol.ErrParams
		}
		if _, err := hex.DecodeString(v.SHA); err != nil {
			return nil, protocol.ErrParams
		}
		n := int((v.Size + pieceSize - 1) / pieceSize)
		count += n
		if count > maxPieces || len(v.Hashes) != 32*n {
			return nil, protocol.ErrParams
		}
		p.stats.Files++
		p.stats.Bytes += v.Size
		for k := 0; k < n; k++ {
			off := int64(k) * pieceSize
			h := hex.EncodeToString(v.Hashes[k*32 : (k+1)*32])
			length := int(min(pieceSize, v.Size-off))
			if prev, ok := p.index[h]; ok {
				if p.pieces[prev].size != length {
					return nil, protocol.ErrParams
				}
				continue
			}
			p.index[h] = len(p.pieces)
			p.pieces = append(p.pieces, piece{i, off, length, h})
		}
	}
	return p, nil
}

// Reject symlink components as well as the leaf. All relative accesses after
// opening the anchor use os.Root, including the final publication.
func plainPath(name string) error {
	for name = filepath.Clean(name); ; name = filepath.Dir(name) {
		st, err := os.Lstat(name)
		if err == nil && st.Mode()&os.ModeSymlink != 0 || err != nil && !os.IsNotExist(err) {
			return protocol.ErrIO
		}
		if filepath.Dir(name) == name {
			return nil
		}
	}
}
func scanSource(ctx context.Context, name string) (*syncPlan, error) {
	abs, err := filepath.Abs(name)
	if err != nil || plainPath(abs) != nil {
		return nil, protocol.ErrIO
	}
	st, err := os.Lstat(abs)
	if err != nil {
		return nil, protocol.ErrIO
	}
	dir, base := filepath.Dir(abs), filepath.Base(abs)
	m := manifest{Tree: st.IsDir()}
	if m.Tree {
		dir, base = abs, "."
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, protocol.ErrIO
	}
	var total int64
	var names int
	err = fs.WalkDir(root.FS(), base, func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return protocol.ErrIO
		}
		if ctx.Err() != nil {
			return protocol.ErrCancelled
		}
		if rel == "." {
			return nil
		}
		names += len(rel)
		if !cleanEntry(rel) || len(m.Entries) >= maxEntries || names > 2<<20 {
			return protocol.ErrParams
		}
		fi, err := d.Info()
		if err != nil || !fi.IsDir() && !fi.Mode().IsRegular() {
			return protocol.ErrIO
		}
		v := syncEntry{Name: rel, Dir: fi.IsDir(), Mode: int64(fi.Mode().Perm())}
		if !v.Dir {
			v.Size = fi.Size()
			if v.Size < 0 || v.Size > maxSyncBytes-total {
				return protocol.ErrLimit
			}
			total += v.Size
			f, err := root.Open(filepath.FromSlash(rel))
			if err != nil {
				return protocol.ErrIO
			}
			defer f.Close()
			if s, e := f.Stat(); e != nil || !os.SameFile(fi, s) {
				return protocol.ErrIO
			}
			h := sha256.New()
			buf := make([]byte, min(pieceSize, v.Size))
			for left := v.Size; left > 0; {
				if ctx.Err() != nil {
					return protocol.ErrCancelled
				}
				b := buf[:min(int64(len(buf)), left)]
				if _, err := io.ReadFull(f, b); err != nil {
					return protocol.ErrIO
				}
				h.Write(b)
				digest := sha256.Sum256(b)
				v.Hashes = append(v.Hashes, digest[:]...)
				left -= int64(len(b))
			}
			if s, e := f.Stat(); e != nil || s.Size() != v.Size || !s.ModTime().Equal(fi.ModTime()) {
				return protocol.ErrIO
			}
			v.SHA = hex.EncodeToString(h.Sum(nil))
		}
		m.Entries = append(m.Entries, v)
		return nil
	})
	if err != nil {
		root.Close()
		return nil, err
	}
	p, err := compilePlan(m)
	if err != nil {
		root.Close()
		return nil, err
	}
	p.root = root
	return p, nil
}
func (p *syncPlan) read(i int) ([]byte, error) {
	if i < 0 || i >= len(p.pieces) {
		return nil, protocol.ErrParams
	}
	x := p.pieces[i]
	v := p.Entries[x.entry]
	name := filepath.FromSlash(v.Name)
	info, err := p.root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() != v.Size {
		return nil, protocol.ErrIO
	}
	f, err := p.root.Open(name)
	if err != nil {
		return nil, protocol.ErrIO
	}
	defer f.Close()
	raw := make([]byte, x.size)
	if _, err = f.ReadAt(raw, x.offset); err != nil || blockHash(raw) != x.hash {
		return nil, protocol.ErrIO
	}
	return raw, nil
}

type localPiece struct {
	path   string
	offset int64
	size   int
}

type syncReceiver struct {
	seeds     map[string]localPiece
	plan      *syncPlan
	cache     *pieceCache
	target    string
	names     []string
	prior     []fs.FileInfo
	unchanged []bool
	have      []byte
	resumed   int64
}

func (s *syncReceiver) inspect(ctx context.Context, dest string) error {
	p := s.plan
	s.target = dest
	prefix := dest
	if plainPath(dest) != nil {
		return protocol.ErrIO
	}
	if info, err := os.Lstat(dest); err == nil {
		if !info.IsDir() {
			if p.Tree || !info.Mode().IsRegular() {
				return protocol.ErrIO
			}
		} else if !p.Tree {
			prefix = filepath.Join(dest, p.Entries[0].Name)
		}
	} else if !os.IsNotExist(err) {
		return protocol.ErrIO
	}
	for _, v := range p.Entries {
		dst := prefix
		if p.Tree {
			dst = filepath.Join(prefix, filepath.FromSlash(v.Name))
		}
		if plainPath(dst) != nil {
			return protocol.ErrIO
		}
		s.names = append(s.names, dst)
		old, err := os.Lstat(dst)
		if err != nil && !os.IsNotExist(err) {
			return protocol.ErrIO
		}
		s.prior = append(s.prior, old)
		same := false
		if old != nil {
			if v.Dir != old.IsDir() || !v.Dir && !old.Mode().IsRegular() {
				return protocol.ErrIO
			}
			if !v.Dir {
				same, err = s.seed(ctx, dst, old, v)
				if err != nil {
					return err
				}
				if !same && old.Mode().Perm()&0222 == 0 {
					return protocol.ErrIO
				}
			}
		}
		s.unchanged = append(s.unchanged, same)
	}
	return nil
}
func (s *syncReceiver) seed(ctx context.Context, path string, old fs.FileInfo, v syncEntry) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, protocol.ErrIO
	}
	defer f.Close()
	if fi, e := f.Stat(); e != nil || !os.SameFile(old, fi) {
		return false, protocol.ErrIO
	}
	h := sha256.New()
	buf := make([]byte, pieceSize)
	// Only seed from the named targets. Never search unrelated directories.
	var offset int64
	for left := min(old.Size(), maxSyncBytes); left > 0; {
		if ctx.Err() != nil {
			return false, protocol.ErrCancelled
		}
		b := buf[:min(int64(len(buf)), left)]
		if _, err := io.ReadFull(f, b); err != nil {
			return false, protocol.ErrIO
		}
		h.Write(b)
		hash := blockHash(b)
		if idx, ok := s.plan.index[hash]; ok && s.have[idx] == 0 {
			if s.seeds == nil {
				s.seeds = make(map[string]localPiece)
			}
			s.seeds[hash] = localPiece{path, offset, len(b)}
			s.have[idx] = 1
		}
		offset += int64(len(b))
		left -= int64(len(b))
	}
	// Reuse the bytes, but stage a replacement through the normal safe
	// mode and read-only checks when executable bits changed.
	return old.Mode().Perm()&0111 == safeFileMode(v.Mode)&0111 &&
		old.Size() == v.Size && hex.EncodeToString(h.Sum(nil)) == v.SHA, nil
}
func (s *syncReceiver) accept(i int, raw []byte) error {
	if i < 0 || i >= len(s.have) {
		return protocol.ErrParams
	}
	x := s.plan.pieces[i]
	if len(raw) != x.size || blockHash(raw) != x.hash {
		return protocol.ErrIO
	}
	if s.have[i] == 1 {
		return nil
	}
	if err := s.cache.put(x, raw); err != nil {
		return err
	}
	s.have[i] = 1
	return nil
}
func (s *syncReceiver) stable() bool {
	for i, path := range s.names {
		if plainPath(path) != nil {
			return false
		}
		old := s.prior[i]
		now, err := os.Lstat(path)
		if s.plan.Entries[i].Dir {
			if err != nil || !now.IsDir() || old != nil && !os.SameFile(old, now) {
				return false
			}
		} else if old == nil {
			if !os.IsNotExist(err) {
				return false
			}
		} else if err != nil || !os.SameFile(old, now) || now.Mode() != old.Mode() || now.Size() != old.Size() || !now.ModTime().Equal(old.ModTime()) {
			return false
		}
	}
	return true
}

func (s *syncReceiver) load(hash string) ([]byte, error) {
	seed, ok := s.seeds[hash]
	if !ok {
		return s.cache.get(hash)
	}
	if plainPath(seed.path) != nil {
		return nil, protocol.ErrIO
	}
	f, err := os.Open(seed.path)
	if err != nil {
		return nil, protocol.ErrIO
	}
	defer f.Close()
	b := make([]byte, seed.size)
	if _, err = f.ReadAt(b, seed.offset); err != nil || blockHash(b) != hash {
		return nil, protocol.ErrIO
	}
	return b, nil
}

type pieceReader struct {
	memo    map[string][]byte
	dst     *syncReceiver
	hashes  []byte
	current *bytes.Reader
}

func (r *pieceReader) Read(b []byte) (int, error) {
	if r.current == nil || r.current.Len() == 0 {
		if len(r.hashes) == 0 {
			return 0, io.EOF
		}
		hash := hex.EncodeToString(r.hashes[:32])
		raw := r.memo[hash]
		if raw == nil {
			data, err := r.dst.load(hash)
			if err != nil {
				return 0, protocol.ErrIO
			}
			raw = data
			if len(r.memo) < 32 {
				r.memo[hash] = data
			}
		}
		r.hashes = r.hashes[32:]
		r.current = bytes.NewReader(raw)
	}
	return r.current.Read(b)
}
func (s *syncReceiver) publish(ctx context.Context) (err error) {
	for _, ok := range s.have {
		if ok != 1 {
			return protocol.ErrIO
		}
	}
	if plainPath(s.target) != nil {
		return protocol.ErrIO
	}
	anchor := filepath.Dir(s.target)
	if info, e := os.Lstat(s.target); e == nil && info.IsDir() {
		anchor = s.target
	}
	for {
		if _, e := os.Lstat(anchor); e == nil {
			break
		} else if !os.IsNotExist(e) || anchor == filepath.Dir(anchor) {
			return protocol.ErrIO
		}
		anchor = filepath.Dir(anchor)
	}
	root, e := os.OpenRoot(anchor)
	if e != nil {
		return protocol.ErrIO
	}
	batch := &transferBatch{root: root}
	defer func() {
		if batch.cleanup() != nil {
			err = protocol.ErrIO
		}
	}()
	if s.plan.Tree {
		rel, e := filepath.Rel(anchor, s.target)
		if e != nil || !filepath.IsLocal(rel) || batch.mkdir(rel, 0755) != nil {
			return protocol.ErrIO
		}
	}
	// Bound hot repeated content to 2 MiB per publication. The assembled
	// file is still hashed and synced before the atomic rename.
	memo := make(map[string][]byte)
	for i, v := range s.plan.Entries {
		if ctx.Err() != nil {
			return protocol.ErrCancelled
		}
		name, e := filepath.Rel(anchor, s.names[i])
		if e != nil || !filepath.IsLocal(name) {
			return protocol.ErrIO
		}
		if v.Dir {
			if err = batch.mkdir(name, safeDirMode(v.Mode)); err != nil {
				return err
			}
			continue
		}
		if s.unchanged[i] {
			if plainPath(s.names[i]) != nil {
				return protocol.ErrIO
			}
			f, e := root.Open(name)
			if e != nil {
				return protocol.ErrIO
			}
			sum, e := fileHash(ctx, f, v.Size)
			f.Close()
			if e != nil || sum != v.SHA {
				return protocol.ErrIO
			}
			continue
		}
		reader := &pieceReader{dst: s, hashes: v.Hashes, memo: memo}
		if err = batch.stage(ctx, name, &tar.Header{Size: v.Size, Mode: v.Mode}, reader); err != nil {
			return err
		}
		staged := batch.files[len(batch.files)-1]
		f, e := root.OpenFile(staged.temp, os.O_RDWR, 0)
		if e != nil {
			return protocol.ErrIO
		}
		sum, e := fileHash(ctx, f, v.Size)
		syncErr := f.Sync()
		if f.Close() != nil || syncErr != nil || e != nil || sum != v.SHA {
			return protocol.ErrIO
		}
	}
	return batch.publishChecked(ctx, s.stable)
}
