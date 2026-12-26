// Package synctest runs the same offline contract against each native
// launcher. It is imported only by platform tests.
package synctest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"octact/core/internal/latch"
	"octact/core/internal/pathguard"
	"octact/core/internal/policy"
	"octact/core/internal/protocol"
	"octact/core/internal/providers/syncprov"
	"octact/core/ports"
)

type faults struct {
	ports.SyncFS
	before, after     func(from, to ports.Entry) error
	full, crossVolume bool
}

// Report a foreign volume only when opening the new transaction directory.
type simulatedMount struct{ ports.Handle }

func (h simulatedMount) Child(name string) (ports.Handle, error) {
	v, err := h.Handle.Child(name)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(name, "tx-") {
		return foreignDir{v}, nil
	}
	return simulatedMount{v}, nil
}

type foreignDir struct{ ports.Handle }

func (h foreignDir) ID() ports.Identity {
	id := h.Handle.ID()
	id.Volume++
	return id
}

func (f *faults) Volume(name string) (ports.Handle, error) {
	h, err := f.SyncFS.Volume(name)
	if err == nil && f.crossVolume {
		return simulatedMount{h}, nil
	}
	return h, err
}

func (f *faults) Available(h ports.Handle) (uint64, error) {
	if f.full {
		return 0, nil
	}
	if d, ok := h.(simulatedMount); ok {
		h = d.Handle
	}
	return f.SyncFS.Available(h)
}

func (f *faults) Create(e ports.Entry, o ports.CreateOptions) (ports.StagedFile, error) {
	if h, ok := e.Dir.(simulatedMount); ok {
		e.Dir = h.Handle
	}
	return f.SyncFS.Create(e, o)
}

func (f *faults) Read(e ports.Entry, strict bool) (io.ReadCloser, ports.Security, error) {
	if h, ok := e.Dir.(simulatedMount); ok {
		e.Dir = h.Handle
	}
	return f.SyncFS.Read(e, strict)
}

func (f *faults) Publish(a, b ports.Entry, c string) error {
	if f.before != nil {
		if err := f.before(a, b); err != nil {
			return err
		}
	}
	if err := f.SyncFS.Publish(a, b, c); err != nil {
		return err
	}
	if f.after != nil {
		return f.after(a, b)
	}
	return nil
}

type fixture struct {
	*testing.T
	fs       *faults
	stop     *latch.Latch
	policy   *policy.Store
	config   []byte
	ticket   syncprov.Ticket
	paths    pathguard.Private
	engine   *syncprov.Engine
	src, dst string
	next     int
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func want(t *testing.T, got, expected error) {
	t.Helper()
	if got != expected {
		t.Fatalf("got %v want %v", got, expected)
	}
}

func setup(t *testing.T, fs ports.SyncFS) *fixture {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	f := &fixture{T: t, fs: &faults{SyncFS: fs}, policy: &policy.Store{}, src: filepath.Join(dir, "src"), dst: filepath.Join(dir, "dst")}
	private := filepath.Join(dir, "private")
	stage := filepath.Join(private, "stage")
	f.paths = pathguard.Private{Install: private, Config: private, Credentials: private, Keys: private, Pairing: private, Audit: private, Requests: private, Staging: stage, Recovery: stage}
	for _, p := range []string{stage, f.src, f.dst} {
		must(t, os.MkdirAll(p, 0700))
	}
	raw, err := os.ReadFile("../../examples/policy.example.yaml")
	must(t, err)
	f.config = []byte(strings.NewReplacer("local_scopes: [readonly]", "local_scopes: [readonly, sync]", "allowed_read_roots: []", "allowed_read_roots: ['"+f.src+"', '"+f.dst+"']", "allowed_write_roots: []", "allowed_write_roots: ['"+f.dst+"']").Replace(string(raw)))
	must(t, f.policy.Apply(f.config))
	f.stop, err = latch.Open(fs, filepath.Join(private, "stop"), latch.Hooks{Cancel: func() {}, ClearQueues: func() {}, AuditPause: func(uint64) {}})
	must(t, err)
	t.Cleanup(func() { must(t, f.stop.Close()) })
	must(t, f.stop.Resume(1, latch.Checks{NoResiduals: true, NoQuarantinedRoots: true, PolicyValid: true, AuditWritable: true, LocalAdminConfirmed: true, IndependentStopReady: true}))
	f.ticket = syncprov.Ticket{Generation: f.stop.Generation(), Authority: policy.Authority{Direction: policy.Local, Generation: 1, LocalACL: []string{"readonly", "sync"}}}
	f.open()
	t.Cleanup(func() {
		if f.engine != nil {
			must(t, f.engine.Close())
		}
	})
	return f
}

func (f *fixture) open() {
	if f.engine != nil {
		must(f.T, f.engine.Close())
	}
	var err error
	f.engine, err = syncprov.Open(f.fs, f.policy, f.stop, f.paths)
	must(f.T, err)
}

func (f *fixture) write(base, name, s string) {
	p := filepath.Join(base, name)
	must(f.T, os.MkdirAll(filepath.Dir(p), 0755))
	must(f.T, os.WriteFile(p, []byte(s), 0644))
}

func (f *fixture) assert(name, s string) {
	b, err := os.ReadFile(filepath.Join(f.dst, name))
	must(f.T, err)
	if string(b) != s {
		f.Fatalf("unexpected content %s", name)
	}
}

func (f *fixture) manifest() syncprov.Manifest {
	m, err := f.engine.Manifest(f.Context(), f.ticket, f.dst)
	must(f.T, err)
	return m
}

type sink struct {
	bytes.Buffer
	ends int
}

func (s *sink) End() error { s.ends++; return nil }
func (f *fixture) plan() (syncprov.Delta, []byte) {
	d, err := f.engine.PlanDelta(f.Context(), f.ticket, f.src, f.manifest())
	must(f.T, err)
	var b sink
	must(f.T, f.engine.PackDelta(f.Context(), f.ticket, f.src, d, &b))
	if b.ends != 1 || int64(b.Len()) != d.Bytes || fmt.Sprintf("%x", sha256.Sum256(b.Bytes())) != d.SHA256 {
		f.Fatal("stream")
	}
	return d, b.Bytes()
}

func claim(context.Context, string, string, syncprov.Delta) error { return nil }
func (f *fixture) apply(ctx context.Context, d syncprov.Delta, b []byte) (syncprov.Result, error) {
	f.next++
	return f.engine.Apply(ctx, f.ticket, fmt.Sprintf("00000000-0000-7000-8000-%012x", f.next), f.dst, d, bytes.NewReader(b), claim)
}

func (f *fixture) sync(n int) {
	f.Helper()
	d, b := f.plan()
	if len(d.Changes) != n {
		f.Fatalf("changes %v", d.Changes)
	}
	result, err := f.apply(f.Context(), d, b)
	must(f.T, err)
	m := f.manifest()
	if result.Revision != m.Revision || len(result.Matched) != n {
		f.Fatal("revision or matched")
	}
	f.Logf("bytes=%d EOF=1 matched=%v revision=%s", d.Bytes, result.Matched, result.Revision)
	for j, i := range d.Changes {
		if i.Path != result.Matched[j] {
			f.Fatal(i.Path)
		}
	}
	for _, i := range m.Items {
		if i.Kind == "dir" {
			f.Logf("dir %s", i.Path)
			continue
		}
		actual, err := os.ReadFile(filepath.Join(f.dst, i.Path))
		must(f.T, err)
		if fmt.Sprintf("%x", sha256.Sum256(actual)) != i.SHA256 {
			f.Fatal(i.Path)
		}
		if i.Path != "extra" {
			source, err := os.ReadFile(filepath.Join(f.src, i.Path))
			must(f.T, err)
			if !bytes.Equal(source, actual) {
				f.Fatal(i.Path)
			}
		}
		f.Logf("file %s size=%d manifest=%s disk=%x MATCH", i.Path, i.Size, i.SHA256, sha256.Sum256(actual))
	}
}

func Run(t *testing.T, fs ports.SyncFS) {
	t.Run("Limits", func(t *testing.T) {
		f := setup(t, fs)
		for j := range 1024 {
			f.write(f.dst, fmt.Sprintf("f-%04d", j), "")
		}
		if len(f.manifest().Items) != 1024 {
			t.Fatal("truncated at limit")
		}
		f.write(f.dst, "one-more", "")
		m, err := f.engine.Manifest(t.Context(), f.ticket, f.dst)
		want(t, err, protocol.ErrLimit)
		if m.Revision != "" || m.Items != nil {
			t.Fatal("partial manifest")
		}
		// Create leaves relative to an open directory. The temporary root
		// alone can push valid relative names past Darwin's PATH_MAX.
		src, err := os.OpenRoot(f.src)
		must(t, err)
		defer src.Close()
		dir := strings.Repeat(strings.Repeat("a", 255)+"/", 3) + "b"
		must(t, src.MkdirAll(dir, 0755))
		leaf, err := src.OpenRoot(dir)
		must(t, err)
		defer leaf.Close()
		prefix := dir + "/"
		name := strings.Repeat("x", 1024-len(prefix))
		if leaf.WriteFile(strings.Repeat("x", 256), nil, 0644) == nil {
			t.Fatal("accepted overlong path component")
		}
		must(t, leaf.WriteFile(name, nil, 0644))
		m, err = f.engine.Manifest(t.Context(), f.ticket, f.src)
		must(t, err)
		if len(m.Items) != 1 || m.Items[0].Path != prefix+name {
			t.Fatal("missing maximum-length path")
		}
		must(t, leaf.WriteFile(name+"x", nil, 0644))
		m, err = f.engine.Manifest(t.Context(), f.ticket, f.src)
		want(t, err, protocol.ErrLimit)
		if m.Revision != "" || m.Items != nil {
			t.Fatal("partial manifest for overlong path")
		}
		must(t, leaf.Remove(name+"x"))
		must(t, leaf.Remove(name))

		// A deeply nested shared prefix exceeds the frame before the item limit.
		for j := range 950 {
			must(t, leaf.WriteFile(fmt.Sprintf("%04d", j)+strings.Repeat("x", 214), nil, 0644))
		}
		m, err = f.engine.Manifest(t.Context(), f.ticket, f.src)
		want(t, err, protocol.ErrLimit)
		if m.Revision != "" || m.Items != nil {
			t.Fatal("partial frame")
		}
	})
	t.Run("NFC", func(t *testing.T) {
		f := setup(t, fs)
		f.write(f.src, "cafe\u0301", "bytes")
		d, b := f.plan()
		if len(d.Changes) != 1 || d.Changes[0].Path != "café" {
			t.Fatal("NFC")
		}
		_, err := f.apply(t.Context(), d, b)
		must(t, err)
		f.assert("café", "bytes")
	})
	t.Run("HardLink", func(t *testing.T) {
		f := setup(t, fs)
		f.write(f.dst, "a", "old")
		must(t, os.Link(filepath.Join(f.dst, "a"), filepath.Join(f.src, "copy")))
		_, err := f.engine.Manifest(t.Context(), f.ticket, f.dst)
		want(t, err, pathguard.Denied)
	})
	t.Run("CrossVolume", func(t *testing.T) {
		f := setup(t, fs)
		f.write(f.src, "a", "new")
		f.write(f.dst, "a", "original")
		d, b := f.plan()
		f.fs.crossVolume = true
		f.open()
		_, err := f.apply(t.Context(), d, b)
		want(t, err, syncprov.IO)
		f.assert("a", "original")
	})
	t.Run("InvalidDelta", func(t *testing.T) {
		f := setup(t, fs)
		f.write(f.src, "a", "1")
		f.write(f.src, "b", "2")
		d, b := f.plan()
		a, z := d.Changes[0], d.Changes[1]
		for _, bad := range [][]syncprov.Item{{a, a}, {z, a}, {{Path: "a", Kind: "dir"}, a}} {
			d.Changes = bad
			_, err := f.apply(t.Context(), d, b)
			want(t, err, protocol.ErrParams)
		}
		d.Changes = []syncprov.Item{a, z}
		d.Changes[0].Size = 512 << 20
		_, err := f.apply(t.Context(), d, b)
		want(t, err, protocol.ErrLimit)
		d.Changes = []syncprov.Item{a, z}
		f.write(f.dst, "extra", "kept")
		must(t, os.Mkdir(filepath.Join(f.dst, "a"), 0755))
		d.Revision = f.manifest().Revision
		_, err = f.apply(t.Context(), d, b)
		want(t, err, protocol.ErrParams)
		f.assert("extra", "kept")
	})
	t.Run("Reservation", func(t *testing.T) {
		f := setup(t, fs)
		f.write(f.src, "a", "1")
		d, b := f.plan()
		id := "00000000-0000-7000-8000-000000000001"
		reject := func(context.Context, string, string, syncprov.Delta) error { return syncprov.Busy }
		for _, tc := range []struct {
			id      string
			reserve syncprov.Reserve
			code    error
		}{{"", claim, protocol.ErrParams}, {id, nil, protocol.ErrParams}, {id, reject, syncprov.Busy}} {
			_, err := f.engine.Apply(t.Context(), f.ticket, tc.id, f.dst, d, bytes.NewReader(b), tc.reserve)
			want(t, err, tc.code)
		}
		if len(f.manifest().Items) != 0 {
			t.Fatal("unreserved write")
		}
	})
	t.Run("ParentSwap", func(t *testing.T) {
		f := setup(t, fs)
		f.write(f.dst, "dir/a", "old")
		f.write(f.src, "dir/a", "new")
		d, b := f.plan()
		f.fs.after = func(_, to ports.Entry) error {
			if to.Name == "intent" {
				// The namespace changes after global recheck but before the first publish.
				must(t, os.Rename(filepath.Join(f.dst, "dir"), filepath.Join(f.dst, "moved")))
				f.write(f.dst, "dir/a", "external")
			}
			return nil
		}
		_, err := f.apply(t.Context(), d, b)
		want(t, err, syncprov.Busy)
		f.assert("dir/a", "external")
		f.assert("moved/a", "old")
	})

	for _, phase := range []string{"intent", "committed", "retired"} {
		t.Run("Restart-"+phase, func(t *testing.T) {
			f := setup(t, fs)
			f.write(f.src, "a", "new")
			f.write(f.dst, "a", "old")
			d, b := f.plan()
			f.fs.after = func(_, z ports.Entry) error {
				if z.Name == phase {
					panic("restart")
				}
				return nil
			}
			func() {
				defer func() {
					if recover() != "restart" {
						t.Fatal("did not reach requested phase")
					}
				}()
				_, _ = f.apply(t.Context(), d, b)
			}()
			f.fs.after = nil
			f.open()
			if phase == "intent" {
				f.assert("a", "old")
			} else {
				f.assert("a", "new")
			}
			must(t, f.engine.Recover())
			entries, err := os.ReadDir(f.paths.Staging)
			must(t, err)
			if len(entries) != 1 || entries[0].Name() != "sync.lock" {
				t.Fatal("staging not retired")
			}
		})
	}
	t.Run("DamagedWAL", func(t *testing.T) {
		f := setup(t, fs)
		f.write(f.dst, "a", "old")
		dir := "tx-" + strings.Repeat("A", 26)
		f.write(f.paths.Staging, dir+"/intent", "truncated")
		want(t, f.engine.Recover(), syncprov.Rollback)
		_, err := f.engine.Manifest(t.Context(), f.ticket, f.dst)
		want(t, err, syncprov.Rollback)
		f.assert("a", "old")
		if _, err = os.Stat(filepath.Join(f.paths.Staging, dir, "intent")); err != nil {
			t.Fatal("lost evidence")
		}
	})
	t.Run("Delta", func(t *testing.T) {
		f := setup(t, fs)
		f.write(f.src, "中文 😀/q\u0301 & space", "test")
		f.write(f.src, "empty", "")
		f.write(f.dst, "extra", "untouched")
		must(t, os.MkdirAll(filepath.Join(f.src, "a/b"), 0755))
		f.sync(5)
		f.write(f.src, "empty", "updated")
		f.sync(1)
		f.sync(0)
		f.assert("extra", "untouched")
	})
	t.Run("MultiChunk", func(t *testing.T) {
		f := setup(t, fs)
		f.write(f.dst, "payload.bin", "old")
		f.write(f.src, "payload.bin", strings.Repeat("0123456789abcdef", 1<<17))
		f.sync(1)
	})
	t.Run("Guards", func(t *testing.T) {
		f := setup(t, fs)
		blocked := []string{"app.db", "settings/local", ".env"}
		for _, p := range blocked {
			f.write(f.dst, p, "secret")
		}
		m := f.manifest()
		if m.Skipped != 3 || len(m.Items) != 0 {
			t.Fatal("private item exposed")
		}
		f.write(f.src, "new", "data")
		d, b := f.plan()
		for _, p := range blocked {
			d.Changes[0].Path = p
			_, err := f.apply(t.Context(), d, b)
			want(t, err, pathguard.Protected)
			f.assert(p, "secret")
		}
		for p, code := range map[string]error{"../outside": pathguard.Denied, "x:stream": pathguard.Denied, "e\u0301": pathguard.Conflict} {
			d.Changes[0].Path = p
			_, err := f.apply(t.Context(), d, b)
			want(t, err, code)
		}
		f.write(f.dst, "NEW", "old")
		_, err := f.engine.PlanDelta(t.Context(), f.ticket, f.src, f.manifest())
		want(t, err, pathguard.Conflict)
		must(t, os.Remove(filepath.Join(f.dst, "NEW")))
		must(t, os.Mkdir(filepath.Join(f.dst, "new"), 0755))
		_, err = f.engine.PlanDelta(t.Context(), f.ticket, f.src, f.manifest())
		want(t, err, protocol.ErrParams)
	})
	t.Run("Integrity", func(t *testing.T) {
		f := setup(t, fs)
		f.write(f.src, "a", "body")
		d, b := f.plan()
		for _, data := range [][]byte{b[:1], append(slices.Clone(b), 1), []byte("xxxx")} {
			_, err := f.apply(t.Context(), d, data)
			want(t, err, syncprov.Mismatch)
		}
		tamper := d
		tamper.SHA256 = strings.Repeat("0", 64)
		_, err := f.apply(t.Context(), tamper, b)
		want(t, err, syncprov.Mismatch)
		f.fs.full = true
		_, err = f.apply(t.Context(), d, b)
		want(t, err, syncprov.IO)
		f.fs.full = false
		f.write(f.dst, "stale", "v")
		_, err = f.apply(t.Context(), d, b)
		want(t, err, syncprov.Busy)
		f.ticket.Authority.LocalACL = []string{"readonly"}
		_, err = f.apply(t.Context(), d, b)
		want(t, err, policy.ErrScope)
	})
	t.Run("Overlap", func(t *testing.T) {
		f := setup(t, fs)
		f.write(f.src, "a", "new")
		must(t, os.Mkdir(filepath.Join(f.dst, "inside"), 0755))
		d, b := f.plan()
		entered, release := make(chan struct{}), make(chan struct{})
		f.fs.before = func(a, _ ports.Entry) error {
			if a.Name == "new-0" {
				close(entered)
				<-release
			}
			return nil
		}
		done := make(chan error, 1)
		go func() { _, err := f.apply(t.Context(), d, b); done <- err }()
		select {
		case <-entered:
			want(t, f.engine.Recover(), syncprov.Busy)
		case err := <-done:
			t.Fatal(err)
		}
		_, err := f.engine.Apply(t.Context(), f.ticket, "", filepath.Join(f.dst, "inside"), d, nil, nil)
		close(release)
		want(t, <-done, nil)
		want(t, err, syncprov.Busy)
	})
	for _, mode := range []string{"Fail", "Cancel", "Pause", "Revoke", "Crash", "Isolate", "External"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t, fs)
			for _, p := range []string{"a", "b", "c"} {
				f.write(f.src, p, "new")
				if p != "b" {
					f.write(f.dst, p, "old")
				}
			}
			d, b := f.plan()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var undo []string
			f.fs.before = func(a, z ports.Entry) error {
				if strings.HasPrefix(z.Name, "undo-") {
					undo = append(undo, z.Name)
				}
				if strings.HasPrefix(a.Name, "old-") {
					undo = append(undo, a.Name)
					if mode == "Isolate" {
						return io.ErrClosedPipe
					}
				}
				return nil
			}
			f.fs.after = func(a, z ports.Entry) error {
				if a.Name != "new-1" {
					return nil
				}
				switch mode {
				case "Cancel":
					cancel()
					return nil
				case "Pause":
					return f.stop.Pause()
				case "Revoke":
					return f.policy.Apply(f.config)
				case "External":
					f.write(f.dst, "b", "external")
				case "Crash":
					panic("crash")
				}
				return io.ErrClosedPipe
			}
			var err error
			func() {
				defer func() {
					if v := recover(); v != nil {
						if mode != "Crash" || v != "crash" {
							panic(v)
						}
						err = io.EOF
					}
				}()
				_, err = f.apply(ctx, d, b)
			}()
			expected := map[string]error{"Fail": syncprov.IO, "Cancel": protocol.Code("ERR_CANCELLED"), "Pause": latch.Paused, "Revoke": policy.ErrRevoked, "Crash": io.EOF, "Isolate": syncprov.Rollback, "External": syncprov.Rollback}
			want(t, err, expected[mode])
			f.fs.before = nil
			f.fs.after = nil
			if mode == "Crash" {
				f.assert("a", "new")
				f.open()
			} else if mode == "Isolate" || mode == "External" {
				if mode == "External" {
					f.assert("b", "external")
				}
				f.open()
				_, err = f.apply(t.Context(), d, b)
				want(t, err, syncprov.Rollback)
				t.Logf("outcome=%v evidence retained and isolation reloaded", err)
				return
			} else if !slices.Equal(undo, []string{"undo-1", "old-0"}) {
				t.Fatal(undo)
			}
			f.assert("a", "old")
			f.assert("c", "old")
			if _, err := os.Stat(filepath.Join(f.dst, "b")); !os.IsNotExist(err) {
				t.Fatal("new file left behind")
			}
			t.Logf("outcome=%v undo=%v original bytes restored", err, undo)
		})
	}
}

// LockConflict holds a native file open across the second replacement,
// so the first replacement must be rolled back.
func LockConflict(t *testing.T, fs ports.SyncFS) {
	f := setup(t, fs)
	for _, name := range []string{"a", "b"} {
		f.write(f.src, name, "new")
		f.write(f.dst, name, "old")
	}
	d, b := f.plan()
	lock, err := os.Open(filepath.Join(f.dst, "b"))
	must(t, err)
	defer lock.Close()
	var published, restored bool
	f.fs.after = func(a, z ports.Entry) error {
		if z.Name == "a" {
			published = published || a.Name == "new-0"
			restored = restored || a.Name == "old-0"
		}
		return nil
	}
	_, err = f.apply(t.Context(), d, b)
	want(t, err, syncprov.IO)
	f.assert("a", "old")
	f.assert("b", "old")
	if !published || !restored {
		t.Fatal("expected replacement followed by rollback")
	}
	t.Logf("native deny-delete lock result=%v first file restored, locked file preserved", err)
}

func RejectLink(t *testing.T, fs ports.SyncFS, link func(target, name string) error) {
	f := setup(t, fs)
	f.write(f.src, "keep", "untouched")
	must(t, link(f.src, filepath.Join(f.dst, "link")))
	_, err := f.engine.Manifest(t.Context(), f.ticket, f.dst)
	want(t, err, pathguard.Denied)
}
