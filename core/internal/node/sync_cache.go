package node

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"octact/core/internal/protocol"
)

// No writable destination path or trusted bitmap is persisted. Each call
// derives its own allowlist from a fresh authenticated manifest and rehashes
// all candidates. Unpublished data stays under the private node home.
const cacheTTL = 24 * time.Hour
const cacheJobs = 16
const cacheDir = "transfer-cache-v1"

type pieceCache struct {
	root       *os.Root
	parent     *os.Root
	lease      io.Closer
	native     Native
	name, path string
	refs       int
	purge      bool
	mu         sync.Mutex
}

var cacheRegistry = struct {
	sync.Mutex
	live map[string]*pieceCache
}{live: make(map[string]*pieceCache)}

func cacheIdentity(secret, peer, source, target string, m manifest) string {
	h := hmac.New(sha256.New, []byte(secret))
	_ = json.NewEncoder(h).Encode([]string{"octact/sync-1", peer, source, target})
	_ = json.NewEncoder(h).Encode(m)
	return hex.EncodeToString(h.Sum(nil))
}
func reserved(name string) (int64, bool) {
	if len(name) < 66 || name[64] != '-' {
		return 0, false
	}
	if _, err := hex.DecodeString(name[:64]); err != nil {
		return 0, false
	}
	n, err := strconv.ParseInt(name[65:], 10, 64)
	return n, err == nil && n >= 0 && n <= maxSyncBytes
}

// Lock the registry across standalone MCP processes as well as goroutines.
// A different process may neither sweep a live lease nor open it for writing.
func (e *Engine) claim(ctx context.Context, key string, size int64) (*pieceCache, error) {
	cacheRegistry.Lock()
	defer cacheRegistry.Unlock()
	base := filepath.Join(e.dir, cacheDir)
	if key == "" {
		if _, err := os.Lstat(base); os.IsNotExist(err) {
			return nil, nil
		}
	}
	if plainPath(base) != nil || e.native.Secure(base) != nil {
		return nil, protocol.ErrIO
	}
	name := key + "-" + strconv.FormatInt(size, 10)
	path := filepath.Join(base, name)
	if c := cacheRegistry.live[path]; c != nil {
		c.refs++
		return c, nil
	}
	index, err := e.native.Lock(filepath.Join(base, "index.lock"))
	if err != nil {
		return nil, protocol.ErrBusy
	}
	defer index.Close()
	parent, err := os.OpenRoot(base)
	if err != nil {
		return nil, protocol.ErrIO
	}
	keep := false
	defer func() {
		if !keep {
			parent.Close()
		}
	}()
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil, protocol.ErrIO
	}
	var jobs int
	var total int64
	exists := false
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nil, protocol.ErrCancelled
		}
		id := entry.Name()
		n, ok := reserved(id)
		if !ok || !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		st, err := entry.Info()
		if err != nil {
			return nil, protocol.ErrIO
		}
		dir := filepath.Join(base, id)
		if cacheRegistry.live[dir] == nil && time.Since(st.ModTime()) > cacheTTL {
			if l, err := e.native.Lock(filepath.Join(dir, "active.lock")); err == nil {
				l.Close()
				if parent.RemoveAll(id) == nil {
					continue
				}
			}
		}
		total += n
		jobs++
		exists = exists || id == name
	}
	if key == "" {
		return nil, nil
	}
	if !exists {
		if jobs >= cacheJobs || size > maxSyncBytes-total {
			return nil, protocol.ErrLimit
		}
		if parent.Mkdir(name, 0700) != nil {
			return nil, protocol.ErrIO
		}
	}
	lease, err := e.native.Lock(filepath.Join(path, "active.lock"))
	if err != nil {
		return nil, protocol.ErrBusy
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		lease.Close()
		return nil, protocol.ErrIO
	}
	if exists {
		if partial, e := os.ReadDir(path); e == nil {
			for _, de := range partial {
				if strings.HasPrefix(de.Name(), "tmp-") && de.Type().IsRegular() {
					_ = root.Remove(de.Name())
				}
			}
		}
	}
	c := &pieceCache{root: root, parent: parent, lease: lease, native: e.native, name: name, path: path, refs: 1}
	keep = true
	cacheRegistry.live[path] = c
	return c, nil
}

func (c *pieceCache) release(discard bool) error {
	cacheRegistry.Lock()
	defer cacheRegistry.Unlock()
	c.purge = c.purge || discard
	c.refs--
	if c.refs != 0 {
		return nil
	}
	delete(cacheRegistry.live, c.path)
	defer c.parent.Close()
	c.root.Close()
	if !c.purge {
		return c.lease.Close()
	}
	// A process can only acquire active.lock under the registry lock.
	index, err := c.native.Lock(filepath.Join(filepath.Dir(c.path), "index.lock"))
	if err != nil {
		c.lease.Close()
		return protocol.ErrIO
	}
	defer index.Close()
	c.lease.Close()
	if c.parent.RemoveAll(c.name) != nil {
		return protocol.ErrIO
	}
	return nil
}

func (c *pieceCache) get(hash string) ([]byte, error) {
	st, err := c.root.Lstat(hash)
	if err != nil || !st.Mode().IsRegular() || st.Size() > pieceSize {
		return nil, protocol.ErrIO
	}
	f, err := c.root.Open(hash)
	if err != nil {
		return nil, protocol.ErrIO
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, pieceSize+1))
	if err != nil || len(raw) > pieceSize || blockHash(raw) != hash {
		return nil, protocol.ErrIO
	}
	return raw, nil
}
func (c *pieceCache) put(x piece, raw []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	temp := "tmp-" + rand.Text()
	f, err := c.root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return protocol.ErrIO
	}
	// A checkpoint is a recoverable hint, not publication. Close before
	// atomic rename and re-hash after every restart. Forcing a disk barrier
	// for each 64 KiB serializes the data path; publish syncs the full file.
	_, err = f.Write(raw)
	if f.Close() != nil || err != nil || c.root.Rename(temp, x.hash) != nil {
		c.root.Remove(temp)
		return protocol.ErrIO
	}
	return nil
}
func (e *Engine) receiver(ctx context.Context, p *syncPlan, peer, src, dst string) (*syncReceiver, error) {
	dest, err := filepath.Abs(dst)
	if err != nil || dst == "" || strings.ContainsRune(dst, 0) {
		return nil, protocol.ErrParams
	}
	key := cacheIdentity(e.store.Settings().Token, peer, src, dest, p.manifest)
	c, err := e.claim(ctx, key, p.stats.Bytes)
	if err != nil {
		return nil, err
	}
	s := &syncReceiver{plan: p, cache: c, have: make([]byte, len(p.pieces))}
	for i, x := range p.pieces {
		if ctx.Err() != nil {
			c.release(false)
			return nil, protocol.ErrCancelled
		}
		if data, err := c.get(x.hash); err == nil && len(data) == x.size {
			s.have[i] = 1
			s.resumed += int64(x.size)
		}
	}
	if err = s.inspect(ctx, dest); err != nil {
		c.release(errors.Is(context.Cause(ctx), protocol.ErrCancelled) || s.resumed == 0)
		return nil, err
	}
	return s, nil
}
