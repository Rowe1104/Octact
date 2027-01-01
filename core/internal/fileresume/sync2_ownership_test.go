//go:build octact_native

package fileresume

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"octact/platform/syncdisk"
)

// Replace a path while retaining its size, contents and modification time.
// Keep the original alive even on filesystems that recycle inode numbers.
func copyOver(t *testing.T, path string) {
	t.Helper()
	st, err := os.Stat(path)
	must(t, err)
	content, err := os.ReadFile(path)
	must(t, err)
	must(t, os.Rename(path, path+".old"))
	must(t, os.WriteFile(path, content, 0600))
	must(t, os.Chtimes(path, st.ModTime(), st.ModTime()))
	now, err := os.Stat(path)
	must(t, err)
	if os.SameFile(st, now) || !now.ModTime().Equal(st.ModTime()) {
		t.Fatal("replacement fixture")
	}
}

func TestSync2SameVersion(t *testing.T) {
	ctx := t.Context()
	for _, what := range []string{"source", "source and pin", "target and pin", "sender pages"} {
		t.Run(what, func(t *testing.T) {
			a, r, o := opened(t, 17, true)
			must(t, r.Transfer(ctx, o.Binding, o, a, nil))
			src := filepath.Join(a.Root, o.Source)
			dst := filepath.Join(r.Root, o.Target)
			want := ErrSource
			switch what {
			case "source", "source and pin":
				copyOver(t, src)
				if what == "source and pin" {
					pin := privateFile(t, a, 0, "source")
					must(t, os.Remove(pin))
					must(t, os.Link(src, pin))
				}
			case "target and pin":
				copyOver(t, dst)
				pin := privateFile(t, r.PlanStore, 0, "previous")
				must(t, os.Remove(pin))
				must(t, os.Link(dst, pin))
				want = ErrTarget
				if err := r.Cancel(ctx, o.Binding, o); !errors.Is(err, want) {
					t.Fatal(err)
				}
			case "sender pages":
				copyOver(t, privateFile(t, a, 0, "pages"))
				want = ErrIntegrity
			}
			if want != ErrTarget {
				if _, err := a.Query(ctx, o.Binding, o.ID); !errors.Is(err, want) {
					t.Fatal("query", err)
				}
				if _, err := a.Page(ctx, o.Binding, o.ID, 0); !errors.Is(err, want) {
					t.Fatal("page", err)
				}
				plan, err := planHash(o)
				must(t, err)
				c := Credit{Plan: plan, Token: [16]byte{1}, BlockRange: BlockRange{0, 1}}
				var dst bytes.Buffer
				if err = a.Send(ctx, o.Binding, o, c, &dst); !errors.Is(err, want) || dst.Len() != 0 {
					t.Fatal("sent after replacement", err)
				}
			}
			if _, err := r.Resume(ctx, o.Binding, o, a, nil); !errors.Is(err, want) {
				t.Fatal("resume", err)
			}
			if err := r.Transfer(ctx, o.Binding, o, a, nil); !errors.Is(err, want) {
				t.Fatal("transfer", err)
			}
			if err := r.Prepare(ctx, o.Binding, o, a); !errors.Is(err, want) {
				t.Fatal("prepare", err)
			}
			checkFile(t, dst, "old")
		})
	}
}

func TestSync2Unowned(t *testing.T) {
	ctx := t.Context()
	for _, what := range []string{"before first credit", "both data links", "extra link", "pages", "progress", "record links", "page link", "directory", "symlink"} {
		t.Run(what, func(t *testing.T) {
			a, r, o := opened(t, 13, true)
			part := partPath(t, r)
			data := privateFile(t, r.PlanStore, 0, "data")
			dir := filepath.Dir(data)
			if what != "before first credit" {
				must(t, r.Transfer(ctx, o.Binding, o, a, nil))
			}
			path := data
			switch what {
			case "before first credit":
				copyOver(t, path)
			case "both data links":
				copyOver(t, path)
				must(t, os.Remove(part))
				must(t, os.Link(path, part))
			case "extra link":
				must(t, os.Link(data, filepath.Join(r.Root, "alias")))
			case "page link":
				must(t, os.Link(filepath.Join(dir, "pages"), filepath.Join(r.Root, "alias")))
			case "pages", "progress":
				path = filepath.Join(dir, what)
				copyOver(t, path)
			case "record links":
				path = filepath.Join(dir, "record")
				copyOver(t, path)
				target := filepath.Join(r.Root, slot(0))
				must(t, os.Remove(target))
				must(t, os.Link(path, target))
			case "directory":
				must(t, os.Rename(dir, dir+".old"))
				must(t, os.Mkdir(dir, 0700))
				files, err := os.ReadDir(dir + ".old")
				must(t, err)
				for _, f := range files {
					must(t, os.Rename(filepath.Join(dir+".old", f.Name()), filepath.Join(dir, f.Name())))
				}
			case "symlink":
				must(t, os.Remove(part))
				if err := os.Symlink(data, part); err != nil {
					t.Skip(err)
				}
				path = part
			}
			st, err := os.Lstat(path)
			must(t, err)
			if _, err = r.Resume(ctx, o.Binding, o, a, nil); !errors.Is(err, ErrIntegrity) {
				t.Fatal("resume", err)
			}
			if err = r.Transfer(ctx, o.Binding, o, a, nil); !errors.Is(err, ErrIntegrity) {
				t.Fatal("transfer", err)
			}
			if err = r.Cancel(ctx, o.Binding, o); !errors.Is(err, ErrIntegrity) {
				t.Fatal("cancel", err)
			}
			after, err := os.Lstat(path)
			must(t, err)
			if !os.SameFile(st, after) || st.Size() != after.Size() {
				t.Fatal("foreign object changed")
			}
			if what != "before first credit" {
				if _, err = os.Lstat(part); err != nil {
					t.Fatal("partial cleanup", err)
				}
			} else if _, err = os.Lstat(part); !os.IsNotExist(err) {
				t.Fatal("adopted private name", err)
			}
			checkFile(t, filepath.Join(r.Root, o.Target), "old")
		})
	}
}

func TestSync2ScratchBoundary(t *testing.T) {
	ctx := t.Context()
	a, b, o := planned(t)
	for _, bad := range []PlanStore{{Root: b.Root}, {Root: directory(t), Disk: testDisk()}} {
		if _, err := receiverFor(bad).Open(ctx, o.Binding, o, pagesFor(a, o)); !errors.Is(err, ErrBinding) {
			t.Fatal(err)
		}
		if _, err := os.Lstat(filepath.Join(bad.Root, planDir)); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	must(t, os.Chmod(b.Root, 0755))
	if _, err := receiverFor(b).Open(ctx, o.Binding, o, pagesFor(a, o)); !errors.Is(err, ErrBinding) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(b.Root, planDir)); !os.IsNotExist(err) {
		t.Fatal("opened untrusted journal", err)
	}
	must(t, os.Chmod(b.Root, 0700))
	_, err := receiverFor(b).Open(ctx, o.Binding, o, pagesFor(a, o))
	must(t, err)
	r := Receiver{PlanStore: b}
	must(t, r.Transfer(ctx, o.Binding, o, a, nil))
	part := partPath(t, r)
	for _, path := range []string{b.Root, filepath.Join(b.Root, planDir), filepath.Dir(part), filepath.Dir(privateFile(t, b, 0, "record")), part} {
		st, err := os.Stat(path)
		must(t, err)
		must(t, os.Chmod(path, st.Mode().Perm()|0040))
		if err = r.Cancel(ctx, o.Binding, o); !errors.Is(err, ErrBinding) {
			t.Fatal(path, err)
		}
		must(t, os.Chmod(path, st.Mode().Perm()))
		if _, err = os.Stat(part); err != nil {
			t.Fatal(err)
		}
	}
	must(t, r.Cancel(ctx, o.Binding, o))
}

type barrierDisk struct {
	syncdisk.Disk
	checkpoint    bool
	failAt, calls int
}

func (d *barrierDisk) Checkpoint(dir *os.File, from, to string) error {
	if d.checkpoint {
		return io.ErrClosedPipe
	}
	return d.Disk.Checkpoint(dir, from, to)
}
func (d *barrierDisk) SyncDir(dir *os.File) error {
	d.calls++
	if d.calls == d.failAt {
		return io.ErrClosedPipe
	}
	return d.Disk.SyncDir(dir)
}

func TestSync2CheckpointFailures(t *testing.T) {
	ctx := t.Context()
	for _, stage := range []string{"rename", "directory", "temporary replacement", "snapshot replacement"} {
		t.Run(stage, func(t *testing.T) {
			a, r, o := opened(t, 9, false)
			if err := r.Transfer(ctx, o.Binding, o, alteredSource{a, func(Credit, io.Writer) error { return io.EOF }}, nil); !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			d := &barrierDisk{}
			r.Disk = d
			var foreign string
			switch stage {
			case "rename":
				d.checkpoint = true
			case "directory":
				d.failAt = 1
			default:
				r.io.sync = func(f *os.File) error {
					if filepath.Base(f.Name()) != "data" {
						foreign = f.Name()
						if stage == "snapshot replacement" {
							foreign = filepath.Join(filepath.Dir(f.Name()), "progress")
						}
						if err := os.Rename(foreign, foreign+".old"); err != nil {
							t.Skip(err)
						}
						must(t, os.WriteFile(foreign, []byte("foreign"), 0600))
					}
					return f.Sync()
				}
			}
			if err := r.Transfer(ctx, o.Binding, o, a, func(context.Context, Durable) error { t.Fatal("false ACK"); return nil }); err == nil {
				t.Fatal("ignored failure")
			}
			if foreign != "" {
				checkFile(t, foreign, "foreign")
				return
			}
			st, err := r.Resume(ctx, o.Binding, o, a, nil)
			must(t, err)
			// Directory sync may fail after the new snapshot became visible.
			// Query it, never infer a missing batch from the error alone.
			if stage == "rename" && st.ReusedBytes != 0 || stage == "directory" && st.ReusedBytes != 9 {
				t.Fatal(st)
			}
		})
	}
}

func TestSync2CancelInterrupted(t *testing.T) {
	ctx := t.Context()
	for stop := 1; stop <= 8; stop++ {
		a, r, o := opened(t, 3, true)
		must(t, r.Transfer(ctx, o.Binding, o, a, nil))
		d := &barrierDisk{failAt: stop}
		r.Disk = d
		if err := r.Cancel(ctx, o.Binding, o); !errors.Is(err, io.ErrClosedPipe) {
			t.Fatal(stop, err)
		}
		q, err := r.Query(ctx, o.Binding, o.ID)
		must(t, err)
		if q.Phase != Cancelling && q.Phase != Cancelled {
			t.Fatal(q.Phase)
		}
		if err = r.Transfer(ctx, o.Binding, o, a, nil); !errors.Is(err, ErrState) {
			t.Fatal(err)
		}
		must(t, r.Cancel(ctx, o.Binding, o))
		checkFile(t, filepath.Join(r.Root, o.Target), "old")
		for _, name := range []string{"previous", "data", "pages"} {
			if _, err = os.Stat(privateFile(t, r.PlanStore, 0, name)); !os.IsNotExist(err) {
				t.Fatal(name, err)
			}
		}
	}
}
