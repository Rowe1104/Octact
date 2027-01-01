//go:build octact_native

package fileresume

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func receiverFor(b PlanStore) Receiver { return Receiver{PlanStore: b} }

func privateFile(t *testing.T, b PlanStore, i int64, name string) string {
	t.Helper()
	root, err := b.root(false)
	must(t, err)
	defer root.Close()
	r, err := b.loadRecord(root, i)
	must(t, err)
	return filepath.Join(b.Root, planDir, r.Dir, name)
}

func planned(t *testing.T) (PlanStore, PlanStore, Offer) {
	t.Helper()
	a, b, files := stores(t)
	must(t, os.WriteFile(filepath.Join(a.Root, files.Source), []byte("source"), 0600))
	p, err := a.Plan(t.Context(), testBinding(), files)
	must(t, err)
	return a, b, p.Offer
}

type childOpen struct {
	Sender, Receiver PlanStore
	Offer            Offer
}

func TestSync2Child(t *testing.T) {
	if os.Getenv("OCTACT_SYNC2_CHILD") != "1" {
		t.Skip("subprocess only")
	}
	var c childOpen
	must(t, json.NewDecoder(os.Stdin).Decode(&c))
	c.Sender.Disk, c.Receiver.Disk = testDisk(), testDisk()
	o := c.Offer
	snapshot, err := c.Sender.Query(t.Context(), o.Binding, o.ID)
	must(t, err)
	if snapshot.Offer != o {
		t.Fatal("sender restart")
	}
	_, err = receiverFor(c.Receiver).Open(t.Context(), o.Binding, o, pagesFor(c.Sender, o))
	if errors.Is(err, ErrBusy) {
		os.Exit(24)
	}
	must(t, err)
	os.Exit(23) // no reply to caller
}

func childCommand(t *testing.T, a, b PlanStore, o Offer) *exec.Cmd {
	t.Helper()
	data, err := json.Marshal(childOpen{a, b, o})
	must(t, err)
	exe, err := os.Executable()
	must(t, err)
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestSync2Child$")
	cmd.Env = append(os.Environ(), "OCTACT_SYNC2_CHILD=1")
	cmd.Stdin = bytes.NewReader(data)
	return cmd
}

func restartOpen(t *testing.T, a, b PlanStore, o Offer) {
	t.Helper()
	cmd := childCommand(t, a, b, o)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 23 {
		t.Fatalf("child: %v %s", err, out)
	}
	q, err := b.Query(t.Context(), o.Binding, o.ID)
	must(t, err)
	again, err := receiverFor(b).Open(t.Context(), o.Binding, o, nil)
	must(t, err)
	if q.Offer != o || q.Phase != Opened || !reflect.DeepEqual(q, again) {
		t.Fatal("replay changed record")
	}
	t.Log("after child exit: queried opened, identical retry fetched no pages")
}

func TestSync2ProcessContention(t *testing.T) {
	a, b, o := planned(t)
	const count = 4
	var offers [count]Offer
	var cmds [count]*exec.Cmd
	for i := range offers {
		p, err := a.Plan(t.Context(), o.Binding, o.Files)
		must(t, err)
		offers[i] = p.Offer
		cmds[i] = childCommand(t, a, b, p.Offer)
	}
	for _, cmd := range cmds {
		must(t, cmd.Start())
	}
	wins := 0
	for i, cmd := range cmds {
		var exit *exec.ExitError
		if err := cmd.Wait(); !errors.As(err, &exit) {
			t.Errorf("worker %d: %v", i, err)
			continue
		}
		q, err := b.Query(t.Context(), o.Binding, offers[i].ID)
		switch exit.ExitCode() {
		case 23:
			wins++
			if err != nil || q.Offer != offers[i] {
				t.Errorf("missing winning record: %v", err)
			}
		case 24:
			if !errors.Is(err, ErrNoPlan) {
				t.Errorf("loser published: %v", err)
			}
		default:
			t.Errorf("worker %d exited %d", i, exit.ExitCode())
		}
	}
	if wins != 1 {
		t.Fatalf("published %d of %d", wins, count)
	}
}

func TestSync2RestartAndBinding(t *testing.T) {
	a, b, o := planned(t)
	dst := filepath.Join(b.Root, o.Target)
	must(t, os.WriteFile(dst, []byte("old"), 0600))
	restartOpen(t, a, b, o)
	ctx := t.Context()
	for i, mutate := range []func(*Offer){
		func(x *Offer) { x.Sender[1]++ },
		func(x *Offer) { x.Receiver[1]++ },
		func(x *Offer) { x.Generation++ },
		func(x *Offer) { x.Pull = !x.Pull },
		func(x *Offer) { x.Source += "2" },
		func(x *Offer) { x.Target += "2" },
		func(x *Offer) { x.Replace = false },
		func(x *Offer) { x.Version.Size++ },
		func(x *Offer) { x.Version.Modified = x.Version.Modified.Add(time.Second) },
		func(x *Offer) { x.Version.SHA256[1]++ },
		func(x *Offer) { x.Manifest[1]++ },
	} {
		x := o
		mutate(&x)
		if _, err := receiverFor(b).Open(ctx, x.Binding, x, nil); !errors.Is(err, ErrBinding) {
			t.Fatalf("conflict %d: %v", i, err)
		}
		if x.Binding != o.Binding {
			if _, err := receiverFor(b).Open(ctx, x.Binding, o, nil); !errors.Is(err, ErrBinding) {
				t.Fatal(err)
			}
			if _, err := b.Query(ctx, x.Binding, x.ID); !errors.Is(err, ErrBinding) {
				t.Fatal(err)
			}
			if _, err := a.Page(ctx, x.Binding, x.ID, 0); !errors.Is(err, ErrBinding) {
				t.Fatal(err)
			}
		}
	}
	x := o
	x.ID[0]++
	if _, err := receiverFor(b).Open(ctx, x.Binding, x, pagesFor(a, o)); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	checkFile(t, dst, "old")
	rewrite(t, dst, "bad")
	if _, err := b.Query(ctx, o.Binding, o.ID); !errors.Is(err, ErrTarget) {
		t.Fatal(err)
	}
	if _, err := receiverFor(b).Open(ctx, o.Binding, o, nil); !errors.Is(err, ErrTarget) {
		t.Fatal(err)
	}
	checkFile(t, dst, "bad")
}

func TestSync2ChangesAndCorruption(t *testing.T) {
	for _, what := range []string{"version", "content", "target appeared", "target replaced", "record", "detached slot", "pages", "truncate", "missing"} {
		t.Run(what, func(t *testing.T) {
			a, b, o := planned(t)
			dst := filepath.Join(b.Root, o.Target)
			src := filepath.Join(a.Root, o.Source)
			if what == "target replaced" {
				must(t, os.WriteFile(dst, []byte("old"), 0600))
			}
			ctx := t.Context()
			_, err := receiverFor(b).Open(ctx, o.Binding, o, pagesFor(a, o))
			must(t, err)
			path := privateFile(t, b, 0, "pages")
			want := ErrIntegrity
			switch what {
			case "version":
				must(t, os.Chtimes(src, time.Now(), time.Now().Add(time.Hour)))
				b, want = a, ErrSource
			case "content":
				rewrite(t, src, "drift!")
				b, want = a, ErrSource
			case "target appeared", "target replaced":
				if what == "target replaced" {
					must(t, os.Remove(dst))
				}
				must(t, os.WriteFile(dst, []byte("old"), 0600))
				want = ErrTarget
			case "record":
				must(t, os.WriteFile(filepath.Join(b.Root, slot(0)), []byte("bad"), 0600))
			case "detached slot":
				name := filepath.Join(b.Root, slot(0))
				data, err := os.ReadFile(name)
				must(t, err)
				must(t, os.Remove(name))
				must(t, os.WriteFile(name, data, 0600))
			case "pages":
				rewrite(t, path, string(make([]byte, 64)))
			case "truncate":
				must(t, os.Truncate(path, 63))
			case "missing":
				must(t, os.Remove(path))
			}
			if q, err := b.Query(ctx, o.Binding, o.ID); !errors.Is(err, want) || q != (PlanStatus{}) {
				t.Fatal(err, q)
			}
			if want == ErrIntegrity {
				if _, err := b.Page(ctx, o.Binding, o.ID, 0); !errors.Is(err, want) {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestSync2Aliases(t *testing.T) {
	a, b, o := planned(t)
	b.LocalSourceRoot = a.Root
	dst := filepath.Join(b.Root, o.Target)
	src := filepath.Join(a.Root, o.Source)
	ctx := t.Context()
	must(t, os.Link(src, dst))
	if _, err := receiverFor(b).Open(ctx, o.Binding, o, pagesFor(a, o)); !errors.Is(err, ErrTarget) {
		t.Fatal(err)
	}
	must(t, os.Remove(dst))
	if os.Symlink(src, dst) == nil {
		if _, err := receiverFor(b).Open(ctx, o.Binding, o, pagesFor(a, o)); !errors.Is(err, ErrTarget) {
			t.Fatal(err)
		}
		must(t, os.Remove(dst))
	}
	for _, name := range []string{"../x", "d/../y", "/x", "z//x", "a\\b", "x:stream", "z. ", ".OCTACT-RESUME-1/data", "\xff", "\uFFFD"} {
		x := o
		x.Target = name
		if _, err := receiverFor(b).Open(ctx, x.Binding, x, pagesFor(a, o)); !errors.Is(err, ErrBinding) {
			t.Fatal(name, err)
		}
	}
	must(t, os.WriteFile(dst, []byte("old"), 0600))
	must(t, os.Link(dst, filepath.Join(b.Root, "alias")))
	_, err := receiverFor(b).Open(ctx, o.Binding, o, pagesFor(a, o))
	must(t, err)
	x := o
	x.ID[0]++
	x.Target = "alias"
	if _, err := receiverFor(b).Open(ctx, x.Binding, x, pagesFor(a, o)); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	checkFile(t, src, "source")
	checkFile(t, dst, "old")
}

func TestSync2OpenDuringChange(t *testing.T) {
	for _, existing := range []bool{false, true} {
		a, b, o := planned(t)
		dst := filepath.Join(b.Root, o.Target)
		if existing {
			must(t, os.WriteFile(dst, []byte("old"), 0600))
			x := o
			x.Replace = false
			if _, err := receiverFor(b).Open(t.Context(), x.Binding, x, nil); !errors.Is(err, ErrTarget) {
				t.Fatal("missing overwrite permission", err)
			}
		}
		_, err := receiverFor(b).Open(t.Context(), o.Binding, o, func(ctx context.Context, i int64) ([]byte, error) {
			if existing {
				rewrite(t, dst, "new")
			} else {
				must(t, os.WriteFile(dst, []byte("new"), 0600))
			}
			return pagesFor(a, o)(ctx, i)
		})
		if !errors.Is(err, ErrTarget) {
			t.Fatal("missed concurrent edit", err)
		}
		if _, err := b.Query(t.Context(), o.Binding, o.ID); !errors.Is(err, ErrNoPlan) {
			t.Fatal("published despite edit", err)
		}
		checkFile(t, dst, "new")
	}
}

func TestSync2JournalHole(t *testing.T) {
	a, b, o := planned(t)
	ctx := t.Context()
	_, err := receiverFor(b).Open(ctx, o.Binding, o, pagesFor(a, o))
	must(t, err)
	x := o
	x.ID[0]++
	x.Target = "another"
	_, err = receiverFor(b).Open(ctx, x.Binding, x, pagesFor(a, o))
	must(t, err)
	must(t, receiverFor(b).Cancel(ctx, o.Binding, o))
	y := x
	y.ID[0]++
	y.Target = "last"
	_, err = receiverFor(b).Open(ctx, y.Binding, y, pagesFor(a, o))
	must(t, err)
	must(t, os.Remove(filepath.Join(b.Root, slot(0))))
	for i := 0; i < 2; i++ {
		if i == 1 {
			must(t, os.Remove(filepath.Join(b.Root, slot(1))))
		}
		if _, err := b.Query(ctx, y.Binding, y.ID); !errors.Is(err, ErrIntegrity) {
			t.Fatal("journal corruption reported as absence", err)
		}
		if _, err := receiverFor(b).Open(ctx, o.Binding, o, pagesFor(a, o)); !errors.Is(err, ErrIntegrity) {
			t.Fatal("reused missing slot", err)
		}
	}
}

func TestSync2Concurrent(t *testing.T) {
	a, b, o := planned(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	next := pagesFor(a, o)
	started, release := make(chan struct{}), make(chan struct{})
	blocked := make(chan error, 1)
	go func() {
		_, err := receiverFor(b).Open(ctx, o.Binding, o, func(ctx context.Context, i int64) ([]byte, error) {
			close(started)
			select {
			case <-release:
				return next(ctx, i)
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
		blocked <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	x := o
	x.ID[0]++
	x.Target = "É"
	const count = 12
	results := make(chan error, count)
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() {
			y := x
			y.ID[1] += byte(i)
			if i%2 == 1 {
				y.Target = "e\u0301"
			}
			_, err := receiverFor(b).Open(ctx, y.Binding, y, next)
			results <- err
		})
	}
	wg.Wait()
	close(results)
	wins := 0
	for err := range results {
		if err == nil {
			wins++
		} else if !errors.Is(err, ErrBusy) {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatal(wins)
	}
	if _, err := receiverFor(b).Open(ctx, o.Binding, o, next); !errors.Is(err, ErrBusy) {
		t.Fatal("both reservations in use", err)
	}
	close(release)
	must(t, <-blocked)
	_, err := receiverFor(b).Open(ctx, o.Binding, o, nil)
	must(t, err)
	_, err = b.Query(ctx, o.Binding, o.ID)
	must(t, err)
	if _, err := os.Lstat(filepath.Join(b.Root, slot(2))); !os.IsNotExist(err) {
		t.Fatal("duplicate publication", err)
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestSync2Failures(t *testing.T) {
	a, b, o := planned(t)
	ctx := t.Context()
	if _, err := o.writeManifest(ctx, shortWriter{}, pagesFor(a, o)); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(err)
	}
	fail := errors.New("page unavailable")
	for _, next := range []PageSource{
		nil,
		func(context.Context, int64) ([]byte, error) { return nil, fail },
		func(context.Context, int64) ([]byte, error) { return make([]byte, pageBytes+1), nil },
		func(context.Context, int64) ([]byte, error) { return make([]byte, 32), nil },
	} {
		if _, err := receiverFor(b).Open(ctx, o.Binding, o, next); err == nil {
			t.Fatal("accepted invalid pages")
		}
	}
	paused, cancel := context.WithCancel(ctx)
	_, err := receiverFor(b).Open(paused, o.Binding, o, func(_ context.Context, i int64) ([]byte, error) { cancel(); return pagesFor(a, o)(ctx, i) })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// Force a real exclusive-create error after the pages have been written.
	var foreign string
	_, err = receiverFor(b).Open(ctx, o.Binding, o, func(ctx context.Context, i int64) ([]byte, error) {
		entries, err := os.ReadDir(filepath.Join(b.Root, planDir))
		must(t, err)
		if len(entries) != 2 || entries[0].Name() != "accounting.lock" {
			t.Fatal("unexpected leftovers")
		}
		foreign = filepath.Join(b.Root, planDir, entries[1].Name(), "record")
		must(t, os.WriteFile(foreign, []byte("foreign"), 0600))
		return pagesFor(a, o)(ctx, i)
	})
	if !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if _, err := b.Query(ctx, o.Binding, o.ID); !errors.Is(err, ErrNoPlan) {
		t.Fatal(err)
	}
	checkFile(t, foreign, "foreign")
	entries, err := os.ReadDir(filepath.Dir(foreign))
	must(t, err)
	if len(entries) != 1 || entries[0].Name() != "record" {
		t.Fatal("owned temporary files left behind")
	}
	if _, err = receiverFor(b).Usage(ctx); !errors.Is(err, ErrIntegrity) {
		t.Fatal("unpublished record ignored", err)
	}
	_, b, _ = stores(t)
	x := o
	x.Version.Size = math.MaxInt64
	_, err = receiverFor(b).Open(ctx, x.Binding, x, func(context.Context, int64) ([]byte, error) { t.Fatal("oversize requested page"); return nil, fail })
	if !errors.Is(err, ErrSpace) {
		t.Fatal(err)
	}
	_, err = receiverFor(b).Open(ctx, o.Binding, o, pagesFor(a, o))
	must(t, err)
}

func TestSync2Unauthenticated(t *testing.T) {
	a, b, files := stores(t)
	for _, binding := range []Binding{
		{}, {Sender: [32]byte{1}, Receiver: [32]byte{1}, Generation: 1},
		{Sender: [32]byte{1}, Receiver: [32]byte{2}},
	} {
		if _, err := a.Plan(t.Context(), binding, files); !errors.Is(err, ErrBinding) {
			t.Fatal(err)
		}
	}
	_, _, o := planned(t)
	stale := o.Binding
	stale.Generation++
	if _, err := receiverFor(b).Open(t.Context(), stale, o, nil); !errors.Is(err, ErrBinding) {
		t.Fatal(err)
	}
	for _, store := range []PlanStore{a, b} {
		if _, err := os.Lstat(filepath.Join(store.Root, planDir)); !os.IsNotExist(err) {
			t.Fatal("created journal before checking binding", err)
		}
	}
}

func TestSync2LinkBoundaries(t *testing.T) {
	a, b, o := planned(t)
	ctx := t.Context()
	symlink := func(src, dst string) {
		t.Helper()
		if err := os.Symlink(src, dst); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
	}
	outside := directory(t)
	symlink(outside, filepath.Join(b.Root, planDir))
	if _, err := receiverFor(b).Open(ctx, o.Binding, o, pagesFor(a, o)); !errors.Is(err, ErrIntegrity) {
		t.Fatal("accepted private directory link", err)
	}
	must(t, os.Remove(filepath.Join(b.Root, planDir)))
	symlink(outside, filepath.Join(b.Root, "linked"))
	x := o
	x.Target = "linked/target"
	if _, err := receiverFor(b).Open(ctx, x.Binding, x, pagesFor(a, o)); !errors.Is(err, ErrBinding) {
		t.Fatal("accepted linked parent", err)
	}
	src := filepath.Join(a.Root, o.Source)
	must(t, os.Rename(src, src+".moved"))
	symlink(src+".moved", src)
	if _, err := a.Query(ctx, o.Binding, o.ID); !errors.Is(err, ErrSource) {
		t.Fatal("accepted linked source", err)
	}
	if _, err := a.Page(ctx, o.Binding, o.ID, 0); !errors.Is(err, ErrSource) {
		t.Fatal("served page after source redirection", err)
	}
	entries, err := os.ReadDir(outside)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("wrote through directory link")
	}
}

func TestSync2ReplacedStaging(t *testing.T) {
	a, b, o := planned(t)
	var path string
	var renameErr error
	_, err := receiverFor(b).Open(t.Context(), o.Binding, o, func(ctx context.Context, i int64) ([]byte, error) {
		entries, err := os.ReadDir(filepath.Join(b.Root, planDir))
		must(t, err)
		path = filepath.Join(b.Root, planDir, entries[1].Name(), "pages")
		if renameErr = os.Rename(path, path+".moved"); renameErr != nil {
			return nil, renameErr
		}
		must(t, os.WriteFile(path, []byte("foreign"), 0600))
		return pagesFor(a, o)(ctx, i)
	})
	if renameErr != nil {
		t.Skipf("cannot rename open file: %v", renameErr)
	}
	if !errors.Is(err, ErrIntegrity) {
		t.Fatal("accepted replaced manifest", err)
	}
	checkFile(t, path, "foreign")
	if _, err := b.Query(t.Context(), o.Binding, o.ID); !errors.Is(err, ErrNoPlan) {
		t.Fatal("published replaced manifest", err)
	}
}

func TestSync2ReplacedRoot(t *testing.T) {
	a, b, o := planned(t)
	var renameErr error
	_, err := receiverFor(b).Open(t.Context(), o.Binding, o, func(ctx context.Context, i int64) ([]byte, error) {
		if renameErr = os.Rename(b.Root, b.Root+".moved"); renameErr != nil {
			return nil, renameErr
		}
		must(t, os.MkdirAll(filepath.Join(b.Root, filepath.Dir(o.Target)), 0700))
		return pagesFor(a, o)(ctx, i)
	})
	if renameErr != nil {
		t.Skipf("cannot rename open directory: %v", renameErr)
	}
	if !errors.Is(err, ErrBinding) {
		t.Fatal("accepted replaced root", err)
	}
	for _, dir := range []string{b.Root, b.Root + ".moved"} {
		if _, err := os.Lstat(filepath.Join(dir, slot(0))); !os.IsNotExist(err) {
			t.Fatal("published after redirection", err)
		}
	}
}
