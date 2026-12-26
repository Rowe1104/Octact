package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func sample(exe, version string) files {
	out := files{}
	for _, name := range []string{exe, "LICENSE", "THIRD_PARTY_NOTICES.txt", "SBOM.json", "desktop/index.html", "desktop/octact-mark.svg", "desktop/assets/" + version + ".js", "desktop/assets/index.123.css"} {
		out[name] = []byte(version + " " + name)
	}
	sign(out)
	return out
}
func sign(f files) {
	delete(f, manifest)
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(f)) {
		fmt.Fprintf(&b, "%s  %s\n", digest(f[name]), name)
	}
	f[manifest] = []byte(b.String())
}

func pack(t *testing.T, system string, f files, extra string, link bool) []byte {
	var buf bytes.Buffer
	var add func(string, []byte, bool)
	if system == "windows" {
		z := zip.NewWriter(&buf)
		add = func(name string, b []byte, isLink bool) {
			h := zip.FileHeader{Name: name}
			if isLink {
				h.SetMode(os.ModeSymlink | 0777)
			}
			w, e := z.CreateHeader(&h)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = w.Write(b); e != nil {
				t.Fatal(e)
			}
		}
		for n, b := range f {
			add(n, b, false)
		}
		if extra != "" {
			add(extra, []byte("x"), link)
		}
		if e := z.Close(); e != nil {
			t.Fatal(e)
		}
	} else {
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		add = func(name string, b []byte, isLink bool) {
			h := tar.Header{Name: name, Size: int64(len(b)), Mode: 0644}
			if name == "octact" {
				h.Mode = 0755
			}
			if isLink {
				h.Typeflag = tar.TypeLink
				h.Linkname = "LICENSE"
				h.Size = 0
				b = nil
			}
			if e := tw.WriteHeader(&h); e != nil {
				t.Fatal(e)
			}
			if len(b) > 0 {
				if _, e := tw.Write(b); e != nil {
					t.Fatal(e)
				}
			}
		}
		for n, b := range f {
			add(n, b, false)
		}
		if extra != "" {
			add(extra, []byte("x"), link)
		}
		if tw.Close() != nil || gz.Close() != nil {
			t.Fatal("close")
		}
	}
	return buf.Bytes()
}

func TestArchives(t *testing.T) {
	for _, system := range []string{"windows", "darwin", "linux"} {
		f := sample(program(system), "first")
		data := pack(t, system, f, "", false)
		if _, e := unpack(data, system); e != nil {
			t.Fatal(system, e)
		}
		if _, e := unpack(data[:len(data)-4], system); e == nil {
			t.Fatal("truncated")
		}
		for _, n := range []string{"../x", "/tmp/x", "C:/test", "desktop/assets/../x.js", "desktop/assets/x.js:stream", "desktop/assets/sub/x.js", "desktop/assets/con.js", "desktop/LICENSE.txt", "LICENSE", "desktop\\assets\\x.js", "desktop/assets/FIRST.js", "policy.local.yaml"} {
			if _, e := unpack(pack(t, system, f, n, false), system); e == nil {
				t.Fatal(system, n)
			}
		}
		delete(f, "LICENSE")
		if _, e := unpack(pack(t, system, f, "LICENSE", true), system); e == nil {
			t.Fatal("link")
		}
		if _, e := unpack(pack(t, system, f, "", false), system); e == nil {
			t.Fatal("missing")
		}
		f["LICENSE"] = []byte("tampered")
		if _, e := unpack(pack(t, system, f, "", false), system); e == nil {
			t.Fatal("digest")
		}
		f["desktop/assets/FIRST.js"] = []byte("collision")
		sign(f)
		if _, e := unpack(pack(t, system, f, "", false), system); e == nil {
			t.Fatal("case alias")
		}
	}
}

type memoryHost struct {
	fail, steps int
	deny        bool
}

func (h *memoryHost) UpdateLock(_ string, _ bool) (*os.File, error) {
	if h.deny {
		return nil, os.ErrPermission
	}
	return os.Open(os.DevNull)
}
func (h *memoryHost) UpdateSafe(*os.File) bool { return !h.deny }
func (h *memoryHost) UpdateMove(a *os.File, src string, b *os.File, dst string) error {
	h.steps++
	if h.fail == h.steps {
		return os.ErrPermission
	}
	to := filepath.Join(b.Name(), dst)
	if _, e := os.Lstat(to); !os.IsNotExist(e) {
		return os.ErrExist
	}
	return os.Rename(filepath.Join(a.Name(), src), to)
}

func installation(t *testing.T) (store, *memoryHost) {
	t.Helper()
	base := filepath.Join(t.TempDir(), "更新 空格 & # 🐙")
	if e := os.MkdirAll(filepath.Join(base, "desktop", "assets"), 0700); e != nil {
		t.Fatal(e)
	}
	root, e := os.OpenRoot(base)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { root.Close() })
	h := new(memoryHost)
	s := store{root, h, "octact"}
	for n, b := range sample(s.exe, "one") {
		if e = s.write(n, b); e != nil {
			t.Fatal(n, e)
		}
	}
	if e = s.write("local.db", []byte("mine")); e != nil {
		t.Fatal(e)
	}
	return s, h
}

func TestTransaction(t *testing.T) {
	s, h := installation(t)
	if r, e := s.prepare("v1.0.0", "v2.0.0", sample(s.exe, "two")); e != nil || s.commit(t.Context(), r) != nil {
		t.Fatal(e)
	} else {
		if _, e = s.Lstat("desktop/assets/one.js"); !os.IsNotExist(e) {
			t.Fatal("stale asset")
		}
		old, tag, e := s.backup(r.id, "v2.0.0")
		if e != nil || tag != "v1.0.0" {
			t.Fatal(tag, e)
		}
		back, e := s.prepare("v2.0.0", tag, old)
		if e != nil || s.commit(t.Context(), back) != nil || s.verify("", r.before, nil) != nil {
			t.Fatal(e)
		}
		if !s.match("local.db", digest([]byte("mine"))) {
			t.Fatal("unmanaged")
		}
	}
	for step := 2; step <= h.steps/2; step++ {
		s, host := installation(t)
		host.fail = step
		rec, e := s.prepare("v1.0.0", "v2.0.0", sample(s.exe, "two"))
		if e != nil {
			t.Fatal(e)
		}
		if e = s.commit(t.Context(), rec); e != errRolledBack || s.verify("", rec.before, nil) != nil {
			t.Fatal(step, e)
		}
	}
}
func TestInterruptAndConflict(t *testing.T) {
	s, h := installation(t)
	next := sample(s.exe, "two")
	r, e := s.prepare("v1.0.0", "v2.0.0", next)
	if e != nil || s.move(r.prefix()+"record", pending) != nil || s.move(s.exe, r.prefix()+"old/"+s.exe) != nil {
		t.Fatal(e)
	}
	if _, e = s.prepare("v1.0.0", "v2.0.0", next); e != errInterrupted {
		t.Fatal(e)
	}
	found, e := s.record(pending)
	if e != nil || s.restore(found) != nil || s.verify("", r.before, nil) != nil {
		t.Fatal(e)
	}
	h.deny = true
	if _, e = s.prepare("v1.0.0", "v2.0.0", next); e != errConflict {
		t.Fatal("permission")
	}
	h.deny = false
	if e = s.write("desktop/assets/two.js", []byte("mine")); e != nil {
		t.Fatal(e)
	}
	if _, e = s.prepare("v1.0.0", "v2.0.0", next); e != errConflict {
		t.Fatal("collision")
	}
	if e = s.WriteFile("LICENSE", []byte("local"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.prepare("v1.0.0", "v2.0.0", sample(s.exe, "one")); e != errConflict {
		t.Fatal("modified")
	}
}
