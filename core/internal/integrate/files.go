package integrate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"

	p "octact/core/internal/protocol"
	"octact/core/ports"
)

type snapshot struct {
	id  ports.Identity
	sec ports.Security
	raw []byte
}

func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

type directory struct {
	ports.SyncFS
	chain []ports.Handle
}

func (d directory) close() {
	for i := len(d.chain) - 1; i >= 0; i-- {
		d.chain[i].Close()
	}
}
func (d directory) parent() ports.Handle { return d.chain[len(d.chain)-1] }
func (d directory) entry(name string, id ports.Identity) ports.Entry {
	return ports.Entry{Dir: d.parent(), Name: name, Expected: id}
}

func pin(fs ports.SyncFS, path string) (directory, error) {
	d := directory{SyncFS: fs}
	vol := filepath.VolumeName(path)
	if !filepath.IsAbs(path) || len(vol) > 2 || filepath.Clean(path) != path {
		return d, denied
	}
	h, e := fs.Volume(strings.ToUpper(vol) + "/")
	if e != nil {
		return d, denied
	}
	d.chain = append(d.chain, h)
	for part := range strings.SplitSeq(filepath.ToSlash(path[len(vol)+1:]), "/") {
		child, e := h.Child(part)
		if e != nil {
			d.close()
			return directory{}, denied
		}
		d.chain = append(d.chain, child)
		if !child.ID().Directory {
			d.close()
			return directory{}, denied
		}
		h = child
	}
	return d, nil
}

func (d directory) read(name string) (snapshot, error) {
	var s snapshot
	h, e := d.parent().Child(name)
	if os.IsNotExist(e) {
		return s, nil
	}
	if e != nil {
		return s, denied
	}
	defer h.Close()
	s.id = h.ID()
	if s.id.Directory {
		return s, denied
	}
	r, sec, e := d.Read(d.entry(name, s.id), true)
	if e != nil {
		return s, denied
	}
	s.sec = sec
	s.raw, e = io.ReadAll(io.LimitReader(r, limit+1))
	if r.Close() != nil || e != nil {
		return s, ioErr
	}
	if len(s.raw) > limit {
		return s, p.ErrLimit
	}
	return s, nil
}
func (s snapshot) exists() bool { return s.id != (ports.Identity{}) }
func (s snapshot) same(t snapshot) bool {
	return s.id == t.id && s.sec == t.sec && bytes.Equal(s.raw, t.raw)
}
func (d directory) matches(name string, s snapshot) bool {
	t, e := d.read(name)
	return e == nil && s.same(t)
}

func (d directory) stage(name string, raw []byte, sec *ports.Security) (snapshot, error) {
	var empty snapshot
	f, e := d.Create(d.entry(name, ports.Identity{}), ports.CreateOptions{Private: true, Preserve: sec})
	if e != nil {
		return empty, ioErr
	}
	n, err := f.Write(raw)
	synced := f.Sync()
	closed := f.Close()
	s, e := d.read(name)
	if err != nil || n != len(raw) || synced != nil || closed != nil || e != nil || !bytes.Equal(s.raw, raw) || !s.exists() {
		if !s.exists() || d.Remove(d.entry(name, s.id)) != nil {
			return empty, rollback
		}
		return empty, ioErr
	}
	return s, nil
}

func (d directory) erase(name string, s snapshot) error {
	if !d.matches(name, s) || d.Remove(d.entry(name, s.id)) != nil {
		return rollback
	}
	if !d.matches(name, snapshot{}) {
		return rollback
	}
	return nil
}

// Replace atomically, retaining the displaced object until the new content,
// permissions and ownership journal have all been verified.
func (d directory) replace(name string, old snapshot, raw []byte, finish func() error) (err error) {
	id, e := p.NewUUIDv7(nil)
	if e != nil {
		return e
	}
	tmp := ".octact-" + id
	backup := tmp + ".old"
	staged, e := d.stage(tmp, raw, &old.sec)
	if e != nil {
		return e
	}
	if !d.matches(name, old) {
		if d.erase(tmp, staged) != nil {
			return rollback
		}
		return conflict
	}
	pub := d.Publish(d.entry(tmp, staged.id), d.entry(name, old.id), backup)
	now, e := d.read(name)
	if e != nil {
		return rollback
	}
	if now.same(old) {
		if d.erase(tmp, staged) != nil {
			return rollback
		}
		return ioErr
	}
	if now.id != staged.id || !bytes.Equal(now.raw, raw) {
		return rollback
	}
	displaced, e := d.read(backup)
	if e != nil {
		return rollback
	}
	if !displaced.exists() {
		backup = tmp
		displaced, e = d.read(backup)
	}
	if e != nil || displaced.id != old.id {
		return rollback
	}
	// A non-cooperating editor can write in-place just before the exchange.
	// Restore its exact displaced value, never our earlier snapshot.
	if !displaced.same(old) {
		err = conflict
	} else if pub == nil && now.sec == old.sec {
		if err = finish(); err == nil {
			if d.erase(backup, old) != nil {
				return rollback
			}
			return nil
		}
	} else {
		err = ioErr
	}
	if !d.matches(name, now) || d.Publish(d.entry(backup, old.id), d.entry(name, now.id), tmp+".failed") != nil || !d.matches(name, displaced) {
		return rollback
	}
	failed, e := d.read(tmp + ".failed")
	if e != nil || failed.id != staged.id || d.erase(tmp+".failed", failed) != nil {
		return rollback
	}
	return err
}
