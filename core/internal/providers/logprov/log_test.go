package logprov

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"octact/core/internal/latch"
	"octact/core/internal/pathguard"
	"octact/core/internal/policy"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

type storage struct{}

func (storage) Lock(path string) (io.Closer, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
}
func (storage) Replace(src, dst string) error { return os.Rename(src, dst) }

func admission(t *testing.T, replace ...string) (*latch.Latch, policy.Lease) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "latch")
	if err := os.WriteFile(path, []byte("clean\n"), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := latch.Open(storage{}, path, latch.Hooks{Cancel: func() {}, ClearQueues: func() {}, AuditPause: func(uint64) {}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := l.Close(); err != nil {
			t.Error(err)
		}
	})
	b, err := os.ReadFile("../../../../examples/policy.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	store := new(policy.Store)
	if err = store.Apply([]byte(strings.NewReplacer(replace...).Replace(string(b)))); err != nil {
		t.Fatal(err)
	}
	return l, policy.Lease{Store: store, Authority: policy.Authority{Direction: policy.Local, Generation: 1, LocalACL: []string{"readonly", "exec"}}, Current: func() bool { return true }}
}

// Model rotation and loss of access deterministically while exercising
// real file offsets and writes in the test's private directory.
type disk struct {
	path            string
	changed, denied bool
}
type node struct {
	*disk
	id   uint64
	file *os.File
}

func (d *disk) Volume(v string) (ports.Handle, error) { return &node{disk: d, id: 1}, nil }
func (n *node) Close() error {
	if n.file != nil {
		return n.file.Close()
	}
	return nil
}
func (n *node) ID() ports.Identity { return ports.Identity{Volume: 1, File: n.id, Directory: n.id < 4} }
func (n *node) Names() ([]string, error) {
	if n.id == 1 {
		return []string{"logs", "private"}, nil
	}
	return []string{"文件😀", "settings", "secret.db", "Alias", "alias"}, nil
}
func (n *node) Child(name string) (ports.Handle, error) {
	id := uint64(2)
	if name == "private" {
		id = 3
	}
	return &node{disk: n.disk, id: id}, nil
}
func (n *node) ReadChild(name string) (ports.Handle, error) {
	if n.denied {
		return nil, os.ErrPermission
	}
	f, err := os.Open(n.path)
	if err != nil {
		return nil, err
	}
	id := uint64(4)
	if n.changed {
		id++
	}
	return &node{disk: n.disk, id: id, file: f}, nil
}
func (n *node) ReadAt(b []byte, off int64) (int, error) { return n.file.ReadAt(b, off) }
func (n *node) ReadSize() (int64, error) {
	st, err := n.file.Stat()
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}

func create(t *testing.T, fs ports.FileSystem, root, priv string) Provider {
	l, lease := admission(t, "allowed_read_roots: []", "allowed_read_roots: ['"+root+"']")
	snap, err := lease.Check(method)
	if err != nil {
		t.Fatal(err)
	}
	roots, globs := snap.ReadPaths()
	g, err := pathguard.New(fs, pathguard.Config{Read: roots, Globs: globs, Private: pathguard.Private{Install: priv, Config: priv, Credentials: priv, Keys: priv, Pairing: priv, Audit: priv, Requests: priv, Staging: priv, Recovery: priv}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(g.Close)
	return Provider{Latch: l, Lease: lease, Generation: l.Generation(), Guard: g}
}
func fixture(t *testing.T, text string) (Provider, *disk) {
	d := &disk{path: filepath.Join(t.TempDir(), "中文 文件😀")}
	if err := os.WriteFile(d.path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return create(t, d, "/logs", "/private"), d
}

func request(path string, lines int, follow bool, extra protocol.Object) []byte {
	p := protocol.Object{"path": path, "lines": lines}
	if follow {
		p["stream"] = strings.Repeat("A", 43)
	}
	for k, v := range extra {
		p[k] = v
	}
	raw, _ := json.Marshal(protocol.Object{"jsonrpc": "2.0", "method": method, "id": "x", "params": protocol.Object{"timeout_ms": 5000, "payload": p}})
	return raw
}

const target = "/logs/文件😀"

func TestLogFilterAndPolicy(t *testing.T) {
	p, _ := fixture(t, "bad a.b\n2026-01-01T00:00:00.000Z a.b\n2026-01-02T00:00:00.000Z a.b\r\n2026-02-31T00:00:00.000Z a.b\n尾 axb")
	r, err := p.Tail(t.Context(), request(target, 5, false, protocol.Object{"pattern": "a.b", "since": "2026-01-02T00:00:00.000Z"}), nil)
	if err != nil || !slices.Equal(r.Lines, []string{"2026-01-02T00:00:00.000Z a.b"}) || r.Truncated {
		t.Fatal(r, err)
	}
	r, err = p.Tail(t.Context(), request(target, 1, false, protocol.Object{"pattern": "a.b", "regex": true}), nil)
	if err != nil || !slices.Equal(r.Lines, []string{"尾 axb"}) || !r.Truncated {
		t.Fatal(r, err)
	}
	if _, err = p.Tail(t.Context(), request(target, 1, false, protocol.Object{"pattern": "[", "regex": true}), nil); err != protocol.ErrParams {
		t.Fatal(err)
	}
	for path, want := range map[string]error{"/private/out": pathguard.Denied, "/logs/../x": pathguard.Denied, "/logs/secret.db": pathguard.Protected, "/logs/settings/x": pathguard.Protected, "/logs/alias": pathguard.Conflict, "/LOGS/文件😀": pathguard.Conflict} {
		if _, err := p.Tail(t.Context(), request(path, 1, false, nil), nil); err != want {
			t.Error(path, err)
		}
	}
}

func TestLogLimits(t *testing.T) {
	for _, v := range []string{"x", "\x00"} {
		p, _ := fixture(t, strings.Repeat(strings.Repeat(v, 8192)+"\n", 600)+"尾😀\n")
		r, err := p.Tail(t.Context(), request(target, 1000, false, nil), nil)
		b, _ := json.Marshal(r)
		if err != nil || !r.Truncated || len(b) > protocol.ResultBudget || len(r.Lines) > 64 || r.Lines[len(r.Lines)-1] != "尾😀" {
			t.Fatal(err, len(b))
		}
	}
	p, _ := fixture(t, strings.Repeat("a", 8193))
	if _, err := p.Tail(t.Context(), request(target, 2, true, nil), func(context.Context, string) error { return nil }); err != protocol.ErrLimit {
		t.Fatal(err)
	}
	p, _ = fixture(t, "\xff")
	if _, err := p.Tail(t.Context(), request(target, 2, false, nil), nil); err != protocol.ErrEncoding {
		t.Fatal(err)
	}
}

func TestFollowStops(t *testing.T) {
	for _, reason := range []string{"truncate", "rotate", "link", "pause", "revoke", "cancel", "stream"} {
		t.Run(reason, func(t *testing.T) {
			p, d := fixture(t, "尾部\n")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var got []string
			var want error = ioError
			var revoked atomic.Bool
			p.Lease.Current = func() bool { return !revoked.Load() }
			_, err := p.Tail(ctx, request(target, 1, true, nil), func(_ context.Context, line string) error {
				got = append(got, line)
				if len(got) == 1 {
					f, err := os.OpenFile(d.path, os.O_WRONLY|os.O_APPEND, 0)
					if err != nil {
						t.Fatal(err)
					}
					if _, err = f.WriteString("追加 😀\n不要发\n"); err != nil {
						t.Fatal(err)
					}
					return f.Close()
				}
				switch reason {
				case "truncate":
					if err := os.Truncate(d.path, 0); err != nil {
						t.Fatal(err)
					}
				case "rotate":
					d.changed = true
				case "link":
					d.denied = true
				case "pause":
					p.Latch.Pause()
					want = latch.Paused
				case "revoke":
					revoked.Store(true)
					want = policy.ErrRevoked
				case "cancel":
					cancel()
					want = protocol.Code("ERR_CANCELLED")
				case "stream":
					want = protocol.ErrStream
					return io.ErrClosedPipe
				}
				return nil
			})
			if err != want || !slices.Equal(got, []string{"尾部", "追加 😀"}) {
				t.Fatal(reason, err, got)
			}
		})
	}
}

func TestFollowBudget(t *testing.T) {
	p, _ := fixture(t, "a\n")
	snap, _ := p.Lease.Check(method)
	roots, globs := snap.ReadPaths()
	pin, err := p.Guard.PinRead(target, roots, globs, false)
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	f, _ := pin.Reader()
	sent := 0
	s := session{Provider: p, pin: pin, file: f, remaining: 12, emit: func(context.Context, string) error { sent++; return nil }}
	if err := s.send(t.Context(), "a"); err != nil || sent != 1 || s.remaining != 0 || !s.result.Truncated {
		t.Fatal(err, sent)
	}
}

func TestFollowDeadlinesAndRevocation(t *testing.T) {
	for _, end := range []string{"cap", "parent", "revoke", "pause"} {
		t.Run(end, func(t *testing.T) {
			p, _ := fixture(t, "first\n")
			raw := bytes.Replace(request(target, 1, true, nil), []byte("5000"), []byte("300000"), 1)
			var revoked atomic.Bool
			p.Lease.Current = func() bool { return !revoked.Load() }
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				var want error
				if end == "parent" {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, time.Second)
					defer cancel()
					want = protocol.Code("ERR_TIMEOUT")
				}
				start := time.Now()
				sent := 0
				r, err := p.Tail(ctx, raw, func(ctx context.Context, line string) error {
					sent++
					switch end {
					case "revoke":
						revoked.Store(true)
						want = policy.ErrRevoked
					case "pause":
						if err := p.Latch.Pause(); err != nil {
							t.Fatal(err)
						}
						want = latch.Paused
					}
					<-ctx.Done()
					return ctx.Err()
				})
				if sent != 1 || err != want {
					t.Fatal(sent, err, want)
				}
				if end == "cap" && (!r.Truncated || r.Lines == nil || len(r.Lines) != 0 || time.Since(start) != 300*time.Second) {
					t.Fatal(r, time.Since(start))
				}
				if (end == "pause" || end == "revoke") && time.Since(start) > 40*time.Millisecond {
					t.Fatal("slow cancellation")
				}
			})
		})
	}
}

func TestLogDecoderAndClip(t *testing.T) {
	const text = "中文😀"
	gb, _ := simplifiedchinese.GB18030.NewEncoder().String(text)
	le, _ := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().String(text)
	be, _ := unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder().String(text)
	for _, tc := range []struct {
		data, encoding string
		want           error
	}{
		{gb, "gb18030", nil}, {le, "utf16le", nil}, {be, "", nil}, {gb, "oem", protocol.ErrEncoding}, {le[:len(le)-2], "", protocol.ErrEncoding}, {"\ufffd", "", protocol.ErrEncoding},
	} {
		p, _ := fixture(t, tc.data)
		extra := protocol.Object{}
		if tc.encoding != "" {
			extra["encoding"] = tc.encoding
		}
		r, err := p.Tail(t.Context(), request(target, 1, false, extra), nil)
		if err != tc.want || err == nil && !slices.Equal(r.Lines, []string{text}) {
			t.Fatal(tc.encoding, r, err)
		}
	}
	p, _ := fixture(t, strings.Repeat("x", 8191)+"😀")
	r, err := p.Tail(t.Context(), request(target, 1, false, nil), nil)
	if err != nil || !r.Truncated || len(r.Lines) != 1 || len(r.Lines[0]) != 8191 {
		t.Fatal(err)
	}
	long, _ := unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder().String(strings.Repeat("中", scanLimit/2) + "\n" + text)
	p, _ = fixture(t, long)
	r, err = p.Tail(t.Context(), request(target, 1, false, nil), nil)
	if err != nil || !r.Truncated || !slices.Equal(r.Lines, []string{text}) {
		t.Fatal(r, err)
	}
}

func TestFollowSplitRuneAndStreamGate(t *testing.T) {
	p, d := fixture(t, "first\npart\xf0\x9f")
	raw := request(target, 1, true, nil)
	if _, err := p.Tail(t.Context(), raw, nil); err != protocol.ErrStream {
		t.Fatal(err)
	}
	var got []string
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := p.Tail(ctx, raw, func(_ context.Context, line string) error {
		got = append(got, line)
		if len(got) > 1 {
			cancel()
			return nil
		}
		f, err := os.OpenFile(d.path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = f.WriteString("\x98\x80\r\n")
		return err
	})
	if err != protocol.Code("ERR_CANCELLED") || !slices.Equal(got, []string{"first", "part😀"}) {
		t.Fatal(err, got)
	}
}

func TestFollowWireLimit(t *testing.T) {
	// A complete block including {"line":""} occupies exactly 8192 bytes.
	line := strings.Repeat("x", 8192-11)
	p, d := fixture(t, line+"\n")
	raw := bytes.Replace(request(target, 1, true, nil), []byte("5000"), []byte("300000"), 1)
	blocks := 0
	r, err := p.Tail(t.Context(), raw, func(ctx context.Context, got string) error {
		blocks++
		if got != line {
			t.Fatal("unexpected block")
		}
		if blocks == 1 {
			f, err := os.OpenFile(d.path, os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = f.WriteString(strings.Repeat(line+"\n", 2048))
			return err
		}
		return nil
	})
	if err != nil || blocks != 2048 || !r.Truncated || r.Lines == nil || len(r.Lines) != 0 {
		t.Fatal(blocks, r, err)
	}
}
