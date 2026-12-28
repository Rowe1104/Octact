package update

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

const pending = ".octact-pending"

var (
	idPattern      = regexp.MustCompile(`^[0-9a-f]{24}$`)
	errConflict    = errors.New("ERR_UPDATE_CONFLICT · 请检查便携包完整性、同名文件及目录权限")
	errBusy        = errors.New("ERR_BUSY · 请在本机暂停并退出此安装的所有实例")
	errInterrupted = errors.New("ERR_UPDATE_PENDING · 更新未完成，请运行 " + program(runtime.GOOS) + " update recover")
	errRolledBack  = errors.New("ERR_UPDATE_ROLLED_BACK · 安装失败，原版本已恢复")
)

type Native interface {
	UpdateLock(string, bool) (*os.File, error)
	UpdateMove(*os.File, string, *os.File, string) error
	UpdateSafe(*os.File) bool
}

type store struct {
	*os.Root
	Native
	exe string
}

func (s store) dir(name string) (*os.File, error) {
	for p := name; ; p = path.Dir(p) {
		st, e := s.Lstat(p)
		if e != nil || !st.IsDir() {
			return nil, errConflict
		}
		if p == "." {
			break
		}
	}
	f, e := s.Open(name)
	if e != nil {
		return nil, errConflict
	}
	if !s.UpdateSafe(f) {
		f.Close()
		return nil, errConflict
	}
	return f, nil
}

func (s store) read(name string, max int64) ([]byte, error) {
	d, e := s.dir(path.Dir(name))
	if e != nil {
		return nil, e
	}
	defer d.Close()
	st, e := s.Lstat(name)
	if os.IsNotExist(e) {
		return nil, os.ErrNotExist
	}
	if e != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > max {
		return nil, errConflict
	}
	f, e := s.Open(name)
	if e != nil {
		return nil, errConflict
	}
	defer f.Close()
	now, e := f.Stat()
	if e != nil || !os.SameFile(st, now) || !s.UpdateSafe(f) {
		return nil, errConflict
	}
	b, e := io.ReadAll(io.LimitReader(f, max+1))
	if e != nil || int64(len(b)) != st.Size() {
		return nil, errConflict
	}
	return b, nil
}

func (s store) write(name string, b []byte) error {
	mode := os.FileMode(0600)
	if path.Base(name) == s.exe {
		mode = 0700
	}
	f, e := s.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if e != nil {
		return errConflict
	}
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	if f.Close() != nil || e != nil {
		return errConflict
	}
	return nil
}

func (s store) move(src, dst string) error {
	a, e := s.dir(path.Dir(src))
	if e != nil {
		return e
	}
	defer a.Close()
	b, e := s.dir(path.Dir(dst))
	if e != nil {
		return e
	}
	defer b.Close()
	if s.UpdateMove(a, path.Base(src), b, path.Base(dst)) != nil {
		return errConflict
	}
	return nil
}

func (s store) verify(prefix string, h hashes, collect files) error {
	left := int64(maxTotal)
	for name, want := range h {
		b, e := s.read(prefix+name, min(left, limit(name, s.exe)))
		if e != nil || digest(b) != want {
			return errConflict
		}
		left -= int64(len(b))
		if collect != nil {
			collect[name] = b
		}
	}
	return nil
}

type record struct {
	id, nonce, from, to string
	before, after       hashes
}

func (r record) prefix() string { return ".octact-" + r.id + "/" }

// The rollback token shown after installation commits to both manifests.
// Rewriting the local backup and its sidecar cannot reuse the same token.
func (r record) token() string {
	return digest([]byte(strings.Join([]string{r.nonce, r.from, r.to, r.before[manifest], r.after[manifest]}, " ")))[:24]
}
func (r record) bytes() []byte {
	return []byte(strings.Join([]string{r.id, r.from, r.to, r.before[manifest], r.after[manifest], r.nonce}, " ") + "\n")
}

func (s store) record(name string) (record, error) {
	var r record
	b, e := s.read(name, 512)
	if e != nil {
		return r, errConflict
	}
	fields := strings.Fields(string(b))
	if len(fields) != 6 || !idPattern.MatchString(fields[0]) || !tagPattern.MatchString(fields[1]) || !tagPattern.MatchString(fields[2]) || !idPattern.MatchString(fields[5]) {
		return r, errConflict
	}
	r.id, r.from, r.to = fields[0], fields[1], fields[2]
	r.nonce = fields[5]
	for i, h := range []*hashes{&r.before, &r.after} {
		data, e := s.read(r.prefix()+[]string{"before", "after"}[i], 32<<10)
		if e != nil {
			return r, errConflict
		}
		if *h, e = index(data, s.exe); e != nil {
			return r, errConflict
		}
	}
	if r.token() != r.id || string(r.bytes()) != string(b) {
		return r, errConflict
	}
	return r, nil
}

func (s store) backup(id, current string) (files, string, error) {
	if !idPattern.MatchString(id) {
		return nil, "", errInvalid
	}
	r, e := s.record(".octact-backup-" + id)
	if e != nil || id != r.id || r.to != current || s.verify("", r.after, nil) != nil {
		return nil, "", errConflict
	}
	if c, e := compare(r.from, r.to); e != nil || c >= 0 {
		return nil, "", errInvalid
	}
	old := files{}
	return old, r.from, s.verify(r.prefix()+"old/", r.before, old)
}

func (s store) prepare(from, to string, next files) (record, error) {
	var r record
	if _, e := s.Lstat(pending); !os.IsNotExist(e) {
		return r, errInterrupted
	}
	old, e := s.read(manifest, 32<<10)
	if e != nil {
		return r, errConflict
	}
	r.before, e = index(old, s.exe)
	if e != nil || s.verify("", r.before, nil) != nil {
		return r, errConflict
	}
	r.after, e = index(next[manifest], s.exe)
	if e != nil || len(next) != len(r.after) {
		return r, errInvalid
	}
	for name := range r.after {
		if r.before[name] == "" {
			if _, e := s.Lstat(name); !os.IsNotExist(e) {
				return r, errConflict
			}
		}
	}
	var entropy [12]byte
	rand.Read(entropy[:])
	r.nonce, r.from, r.to = hex.EncodeToString(entropy[:]), from, to
	r.id = r.token()
	prefix := r.prefix()
	for _, sub := range []string{"", "old", "old/desktop", "old/desktop/assets", "next", "next/desktop", "next/desktop/assets"} {
		if s.Mkdir(path.Clean(prefix+sub), 0700) != nil {
			return r, errConflict
		}
	}
	for name, want := range r.after {
		if digest(next[name]) != want || s.write(prefix+"next/"+name, next[name]) != nil {
			return r, errConflict
		}
	}
	if s.write(prefix+"before", old) != nil || s.write(prefix+"after", next[manifest]) != nil || s.write(prefix+"record", r.bytes()) != nil || s.verify(prefix+"next/", r.after, nil) != nil {
		return r, errConflict
	}
	return r, nil
}

// Change the executable last. An interruption in the two-rename window
// leaves the old executable runnable from the transaction's old directory.
func (s store) order(r record) []string {
	names := maps.Clone(r.before)
	maps.Copy(names, r.after)
	delete(names, s.exe)
	return append(slices.Sorted(maps.Keys(names)), s.exe)
}

func (s store) match(name, want string) bool {
	b, e := s.read(name, limit(path.Base(name), s.exe))
	return want != "" && e == nil && digest(b) == want
}

// Reopen the exact transaction the user confirmed. The marker lock
// excludes the original writer and other recovery attempts. Image locks
// follow both binaries across renames, including the missing-image gap.
func (s store) recover(ctx context.Context, approved record) error {
	if ctx.Err() != nil {
		return errTimedOut
	}
	mark, e := lockImage(s.Native, filepath.Join(s.Name(), pending), true)
	if e != nil {
		return e
	}
	defer mark.Close()
	r, e := s.record(pending)
	if e != nil || r.id != approved.id {
		return errConflict
	}
	for _, prefix := range []string{"", r.prefix() + "old/", r.prefix() + "next/"} {
		name := prefix + s.exe
		parent, e := s.dir(path.Dir(name))
		if e != nil {
			return e
		}
		parent.Close()
		if _, e = s.Lstat(name); os.IsNotExist(e) {
			continue
		}
		f, e := lockImage(s.Native, filepath.Join(s.Name(), name), true)
		if e != nil {
			return e
		}
		defer f.Close()
		if !s.UpdateSafe(f) {
			return errConflict
		}
	}
	return s.restore(r)
}

// Only move a file back when its digest and its location prove which
// step ran. Repeating recovery after another interruption is safe.
func (s store) restore(r record) error {
	for _, name := range s.order(r) {
		old, next := r.prefix()+"old/"+name, r.prefix()+"next/"+name
		if r.before[name] != "" && !s.match(old, r.before[name]) {
			if !s.match(name, r.before[name]) {
				return errInterrupted
			}
			continue
		}
		if _, e := s.Lstat(name); !os.IsNotExist(e) {
			if !s.match(name, r.after[name]) || s.move(name, next) != nil {
				return errInterrupted
			}
		}
		if r.before[name] != "" && s.move(old, name) != nil {
			return errInterrupted
		}
	}
	if s.verify("", r.before, nil) != nil || s.move(pending, ".octact-aborted-"+r.id) != nil {
		return errInterrupted
	}
	return nil
}

func (s store) commit(ctx context.Context, r record) error {
	lock, e := s.UpdateLock(filepath.Join(s.Name(), r.prefix(), "record"), true)
	if e != nil {
		return errConflict
	}
	defer lock.Close()
	if ctx.Err() != nil {
		return errTimedOut
	}
	if s.verify("", r.before, nil) != nil {
		return errConflict
	}
	if s.move(r.prefix()+"record", pending) != nil {
		if _, e := s.Lstat(pending); !os.IsNotExist(e) {
			return errInterrupted
		}
		return errConflict
	}
	fail := func() error {
		if s.restore(r) != nil {
			return errInterrupted
		}
		return errRolledBack
	}
	for _, name := range s.order(r) {
		if ctx.Err() != nil {
			return fail()
		}
		if h := r.before[name]; h != "" {
			if !s.match(name, h) || s.move(name, r.prefix()+"old/"+name) != nil {
				return fail()
			}
		}
		if h := r.after[name]; h != "" {
			if !s.match(r.prefix()+"next/"+name, h) || s.move(r.prefix()+"next/"+name, name) != nil {
				return fail()
			}
		}
	}
	if s.verify("", r.after, nil) != nil || s.verify(r.prefix()+"old/", r.before, nil) != nil {
		return fail()
	}
	if s.move(pending, ".octact-backup-"+r.id) != nil {
		// A directory sync can fail *after* publication. Never run an
		// unguarded rollback once the pending marker has disappeared.
		if _, e := s.Lstat(pending); e != nil {
			return errors.New("ERR_UPDATE_UNCERTAIN · 请复核当前版本和备份 " + r.id)
		}
		return fail()
	}
	return nil
}
