//go:build octact_native

package fileresume

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"octact/platform/syncdisk"
)

func retentionFixture(t *testing.T) (PlanStore, Receiver, Offer, *time.Time) {
	t.Helper()
	a, b, o := planned(t)
	now := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	r := receiverFor(b)
	r.Now = func() time.Time { return now }
	_, err := r.Open(t.Context(), o.Binding, o, pagesFor(a, o))
	must(t, err)
	return a, r, o, &now
}

func assertExpired(t *testing.T, r Receiver, o Offer) {
	t.Helper()
	ctx := t.Context()
	for _, query := range []func(context.Context, Binding, [16]byte) (PlanStatus, error){r.Query, r.PlanStore.Query} {
		st, err := query(ctx, o.Binding, o.ID)
		must(t, err)
		if st.Phase != Expired || st.Receipt != nil || st.Offer != o {
			t.Fatal(st)
		}
	}
	_, openErr := r.Open(ctx, o.Binding, o, func(context.Context, int64) ([]byte, error) { t.Fatal("requested page"); return nil, nil })
	_, pageErr := r.Page(ctx, o.Binding, o.ID, 0)
	_, resumeErr := r.Resume(ctx, o.Binding, o, nil, nil)
	_, commitErr := r.Commit(ctx, o.Binding, o, nil)
	for _, err := range []error{openErr, pageErr, resumeErr, commitErr, r.Transfer(ctx, o.Binding, o, nil, nil), r.Prepare(ctx, o.Binding, o, nil), r.Cancel(ctx, o.Binding, o)} {
		if !errors.Is(err, ErrState) && !errors.Is(err, ErrUnknown) {
			t.Fatal("replay", err)
		}
	}
	if u := usage(t, r); u.Records != 1 || u.Active != 0 || u.Reserved != 0 || u.Receipts != 0 || u.Manifests != 0 {
		t.Fatal(u)
	}
}

func TestSync2RetentionClock(t *testing.T) {
	ctx := t.Context()
	a, r, o, now := retentionFixture(t)
	*now = now.Add(23 * time.Hour)
	updated := *now
	must(t, r.Transfer(ctx, o.Binding, o, a, func(context.Context, Durable) error {
		*now = updated.Add(receiptLifetime)
		if err := r.CollectSynthetic(ctx, o.Binding, o); !errors.Is(err, ErrBusy) {
			t.Fatal("missing task lock", err)
		}
		return nil
	}))
	for _, age := range []time.Duration{-time.Hour, partialLifetime - time.Nanosecond} {
		*now = updated.Add(age)
		must(t, r.CollectSynthetic(ctx, o.Binding, o))
		checkFile(t, partPath(t, r), "source")
	}
	*now = updated.Add(partialLifetime)
	bad := o.Binding
	bad.Generation++
	if err := r.CollectSynthetic(ctx, bad, o); !errors.Is(err, ErrBinding) {
		t.Fatal("revoked", err)
	}
	other := o
	other.Target = "other"
	if err := r.CollectSynthetic(ctx, o.Binding, other); !errors.Is(err, ErrBinding) {
		t.Fatal(err)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if err := r.CollectSynthetic(stopped, o.Binding, o); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	checkFile(t, partPath(t, r), "source")
	must(t, r.CollectSynthetic(ctx, o.Binding, o))
	*now = updated
	must(t, r.CollectSynthetic(ctx, o.Binding, o))
	for _, path := range []string{partPath(t, r), privateFile(t, r.PlanStore, 0, "data"), privateFile(t, r.PlanStore, 0, "pages")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal(path, err)
		}
	}
	assertExpired(t, receiverFor(r.PlanStore), o)
	next := o
	next.ID[0] ^= 1
	_, err := r.Open(ctx, next.Binding, next, pagesFor(a, o))
	must(t, err)
	if _, err := r.Open(ctx, o.Binding, o, nil); !errors.Is(err, ErrUnknown) {
		t.Fatal(err)
	}
}

func TestSync2RetentionReceipt(t *testing.T) {
	ctx := t.Context()
	a, r, o, now := retentionFixture(t)
	must(t, r.Transfer(ctx, o.Binding, o, a, nil))
	*now = now.Add(time.Hour)
	must(t, r.Prepare(ctx, o.Binding, o, a))
	*now = now.Add(2 * partialLifetime)
	if err := r.CollectSynthetic(ctx, o.Binding, o); !errors.Is(err, ErrState) {
		t.Fatal(err)
	}
	receipt, err := r.Commit(ctx, o.Binding, o, a)
	must(t, err)
	dst := filepath.Join(r.Root, o.Target)
	must(t, os.Rename(dst, dst+".delivered"))
	must(t, os.WriteFile(dst, []byte("new"), 0600))
	must(t, os.WriteFile(partPath(t, r), []byte("foreign"), 0600))
	*now = now.Add(receiptLifetime - time.Nanosecond)
	must(t, r.CollectSynthetic(ctx, o.Binding, o))
	if queryReceipt(t, r, o, 0) != receipt {
		t.Fatal("early expiry")
	}
	*now = now.Add(time.Nanosecond)
	must(t, r.CollectSynthetic(ctx, o.Binding, o))
	assertExpired(t, receiverFor(r.PlanStore), o)
	checkFile(t, dst, "new")
	checkFile(t, dst+".delivered", "source")
	checkFile(t, partPath(t, r), "foreign")
}

func TestSync2RetentionEvidence(t *testing.T) {
	ctx := t.Context()
	for _, stop := range []string{"after intent", "after rename", "after receipt"} {
		t.Run(stop, func(t *testing.T) {
			a, r, o := prepared(t, 7, false)
			crashCommit(t, a, r, o, stop)
			r.Now = func() time.Time { return time.Now().Add(2 * receiptLifetime) }
			if err := r.CollectSynthetic(ctx, o.Binding, o); !errors.Is(err, ErrUnknown) {
				t.Fatal(err)
			}
			if usage(t, r).Active != 1 {
				t.Fatal("reservation lost")
			}
			pin := privateFile(t, r.PlanStore, 0, "data")
			checkFile(t, pin, "*******")
			switch stop {
			case "after rename":
				must(t, os.Remove(filepath.Join(r.Root, o.Target)))
				if _, err := r.Query(ctx, o.Binding, o.ID); !errors.Is(err, ErrUnknown) {
					t.Fatal(err)
				}
				if err := r.CollectSynthetic(ctx, o.Binding, o); !errors.Is(err, ErrUnknown) {
					t.Fatal(err)
				}
				checkFile(t, pin, "*******")
			case "after intent":
				q, err := r.Query(ctx, o.Binding, o.ID)
				must(t, err)
				if q.Phase != Unpublished || !errors.Is(r.CollectSynthetic(ctx, o.Binding, o), ErrState) {
					t.Fatal(q)
				}
				checkFile(t, pin, "*******")
			case "after receipt":
				queryReceipt(t, r, o, 0)
			}
		})
	}
}

func TestSync2RetentionForeign(t *testing.T) {
	for _, kind := range []string{"pages", "previous", "part", "data", "extra", "target", "symlink", "parent", "record", "progress"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			a, r, o := opened(t, 7, true)
			must(t, r.Transfer(ctx, o.Binding, o, a, nil))
			r.Now = func() time.Time { return time.Now().Add(2 * receiptLifetime) }
			dst, part := filepath.Join(r.Root, o.Target), partPath(t, r)
			path := privateFile(t, r.PlanStore, 0, kind)
			switch kind {
			case "part":
				path = part
			case "target":
				path = dst
			case "extra":
				must(t, os.Link(part, path))
			case "record", "progress":
				path += ".extra"
				must(t, os.Link(privateFile(t, r.PlanStore, 0, kind), path))
			case "symlink":
				path = part
				must(t, os.Remove(path))
				if err := os.Symlink(dst, path); err != nil {
					t.Skip(err)
				}
			case "parent":
				dir := filepath.Dir(dst)
				must(t, os.Rename(dir, dir+".real"))
				if err := os.Symlink(dir+".real", dir); err != nil {
					t.Skip(err)
				}
				path = part
			}
			switch kind {
			case "extra", "symlink", "parent", "record", "progress":
			default:
				must(t, os.Rename(path, path+".orig"))
				must(t, os.WriteFile(path, []byte("foreign"), 0600))
			}
			before, err := os.Lstat(path)
			must(t, err)
			if err := r.CollectSynthetic(ctx, o.Binding, o); err == nil {
				t.Fatal("cleaned conflicting files")
			}
			after, err := os.Lstat(path)
			must(t, err)
			if !os.SameFile(before, after) {
				t.Fatal("replaced foreign file")
			}
			if kind != "target" {
				checkFile(t, dst, "old")
			}
			if kind != "part" && kind != "symlink" {
				checkFile(t, part, "*******")
			}
		})
	}
}

// Stop after a directory barrier, with the previous deletion already visible.
type stopCleanup struct {
	syncdisk.Disk
	path string
	stop func()
}

func (d stopCleanup) SyncDir(dir *os.File) error {
	if err := d.Disk.SyncDir(dir); err != nil {
		return err
	}
	if _, err := os.Lstat(d.path); os.IsNotExist(err) {
		d.stop()
	}
	return nil
}
func TestSync2RetentionChild(t *testing.T) {
	name := os.Getenv("OCTACT_RETENTION_STOP")
	if name == "" {
		t.Skip("subprocess only")
	}
	var c childOpen
	must(t, json.NewDecoder(os.Stdin).Decode(&c))
	c.Receiver.Disk = testDisk()
	r := receiverFor(c.Receiver)
	if name == "import" {
		_, err := r.Open(t.Context(), c.Offer.Binding, c.Offer, func(context.Context, int64) ([]byte, error) { os.Exit(31); return nil, nil })
		t.Fatal("missed import stop", err)
	}
	r.Now = func() time.Time { return time.Now().Add(2 * receiptLifetime) }
	r.Disk = stopCleanup{path: name, stop: func() { os.Exit(31) }}
	t.Fatal("missed cleanup stop", r.CollectSynthetic(t.Context(), c.Offer.Binding, c.Offer))
}

func TestSync2RetentionInterrupt(t *testing.T) {
	for _, stage := range []string{"import", "part", "data", "pages", "receipt", "revoked"} {
		t.Run(stage, func(t *testing.T) {
			ctx := t.Context()
			a, b, o := planned(t)
			r := receiverFor(b)
			path := "import"
			if stage != "import" {
				_, err := r.Open(ctx, o.Binding, o, pagesFor(a, o))
				must(t, err)
				must(t, r.Transfer(ctx, o.Binding, o, a, nil))
				path = partPath(t, r)
				switch stage {
				case "data", "pages":
					path = privateFile(t, b, 0, stage)
				case "receipt":
					must(t, r.Prepare(ctx, o.Binding, o, a))
					_, err = r.Commit(ctx, o.Binding, o, a)
					must(t, err)
					path = privateFile(t, b, 0, "pages")
				}
			}
			if stage == "revoked" {
				attempt, cancel := context.WithCancel(ctx)
				defer cancel()
				r.Now = func() time.Time { return time.Now().Add(2 * partialLifetime) }
				r.Disk = stopCleanup{path: path, stop: cancel}
				if err := r.CollectSynthetic(attempt, o.Binding, o); !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
				checkFile(t, privateFile(t, b, 0, "data"), "source")
				r = receiverFor(b)
			} else {
				data, err := json.Marshal(childOpen{a, b, o})
				must(t, err)
				exe, err := os.Executable()
				must(t, err)
				cmd := exec.CommandContext(ctx, exe, "-test.run=^TestSync2RetentionChild$")
				cmd.Env = append(os.Environ(), "OCTACT_RETENTION_STOP="+path)
				cmd.Stdin = bytes.NewReader(data)
				out, err := cmd.CombinedOutput()
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 31 {
					t.Fatalf("missed stop %s %v %s", stage, err, out)
				}
			}
			u := usage(t, r)
			if stage == "import" {
				if u.Pending != 1 || u.Active != 1 || u.Reserved != uint64(o.Version.Size)+metadataAllowance+o.manifestBytes() {
					t.Fatal(u)
				}
				return
			}
			if stage != "receipt" && u.Active != 1 {
				t.Fatal("released before cleanup", u)
			}
			if _, err := r.Query(ctx, o.Binding, o.ID); !errors.Is(err, ErrUnknown) {
				t.Fatal(err)
			}
			if _, err := r.Commit(ctx, o.Binding, o, a); err == nil {
				t.Fatal("replayed")
			}
			must(t, r.CollectSynthetic(ctx, o.Binding, o))
			assertExpired(t, r, o)
			if stage == "receipt" {
				checkFile(t, filepath.Join(r.Root, o.Target), "source")
			}
		})
	}
}

func TestSync2RetentionPrivateRoot(t *testing.T) {
	ctx := t.Context()
	_, r, o, now := retentionFixture(t)
	*now = now.Add(partialLifetime)
	if runtime.GOOS == "windows" {
		// A child inherited from the protected root has no protected DACL.
		// Use a real unprotected root without changing any ACL.
		parent := r.Root
		r.Root = filepath.Join(parent, scratchPrefix+"inherited")
		must(t, os.Mkdir(r.Root, 0700))
		for _, name := range []string{planDir, filepath.Dir(o.Target)} {
			must(t, os.Rename(filepath.Join(parent, name), filepath.Join(r.Root, name)))
		}
	} else {
		must(t, os.Chmod(r.Root, 0755))
	}
	if err := r.CollectSynthetic(ctx, o.Binding, o); !errors.Is(err, ErrBinding) {
		t.Fatal("nonprivate root", err)
	}
	if _, err := r.Usage(ctx); !errors.Is(err, ErrBinding) {
		t.Fatal("nonprivate usage", err)
	}
	if runtime.GOOS == "windows" {
		parent := filepath.Dir(r.Root)
		for _, name := range []string{planDir, filepath.Dir(o.Target)} {
			must(t, os.Rename(filepath.Join(r.Root, name), filepath.Join(parent, name)))
		}
		r.Root = parent
	} else {
		must(t, os.Chmod(r.Root, 0700))
	}
	must(t, r.CollectSynthetic(ctx, o.Binding, o))
	assertExpired(t, r, o)
}

func TestSync2RetentionBeforeBody(t *testing.T) {
	a, r, o, now := retentionFixture(t)
	ctx := t.Context()
	pin := privateFile(t, r.PlanStore, 0, "data")
	must(t, os.Rename(pin, pin+".original"))
	must(t, os.WriteFile(pin, []byte("other"), 0600))
	*now = now.Add(partialLifetime)
	for _, err := range []error{r.Transfer(ctx, o.Binding, o, a, nil), r.CollectSynthetic(ctx, o.Binding, o), r.Cancel(ctx, o.Binding, o)} {
		if !errors.Is(err, ErrIntegrity) {
			t.Fatal("adopted unowned data", err)
		}
	}
	checkFile(t, pin, "other")
	if _, err := os.Lstat(partPath(t, r)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

type refusePrivate struct {
	syncdisk.Disk
	leaf string
}

func (d refusePrivate) Private(f *os.File, root bool) error {
	if filepath.Base(f.Name()) == d.leaf {
		return os.ErrPermission
	}
	return d.Disk.Private(f, root)
}
func TestSync2RetentionObjectPrivacy(t *testing.T) {
	for _, name := range []string{planDir, "record", "progress", "pages", "data"} {
		t.Run(name, func(t *testing.T) {
			a, r, o, now := retentionFixture(t)
			must(t, r.Transfer(t.Context(), o.Binding, o, a, nil))
			*now = now.Add(partialLifetime)
			r.Disk = refusePrivate{leaf: name}
			if err := r.CollectSynthetic(t.Context(), o.Binding, o); !errors.Is(err, ErrBinding) {
				t.Fatal(err)
			}
			r.Disk = testDisk()
			checkFile(t, partPath(t, r), "source")
			st, err := r.Query(t.Context(), o.Binding, o.ID)
			must(t, err)
			if st.Phase != Receiving {
				t.Fatal(st.Phase)
			}
		})
	}
}

type readingDisk struct {
	syncdisk.Disk
	during func()
}

func (d readingDisk) TryReadLock(f *os.File) (bool, error) {
	ok, err := d.Disk.TryReadLock(f)
	if ok {
		d.during()
	}
	return ok, err
}

func TestSync2RetentionReaders(t *testing.T) {
	ctx := t.Context()
	a, r, o, now := retentionFixture(t)
	must(t, r.Transfer(ctx, o.Binding, o, a, nil))
	*now = now.Add(partialLifetime)
	reader := r.PlanStore
	n := 0
	reader.Disk = readingDisk{during: func() {
		n++
		if err := r.CollectSynthetic(ctx, o.Binding, o); !errors.Is(err, ErrBusy) {
			t.Fatal("collected while reading", err)
		}
		checkFile(t, partPath(t, r), "source")
	}}
	_, err := reader.Page(ctx, o.Binding, o.ID, 0)
	must(t, err)
	_, err = reader.Query(ctx, o.Binding, o.ID)
	must(t, err)
	_, err = receiverFor(reader).Open(ctx, o.Binding, o, nil)
	must(t, err)
	if n != 3 {
		t.Fatal(n)
	}
	must(t, r.CollectSynthetic(ctx, o.Binding, o))
	assertExpired(t, r, o)
}

func TestSync2RetentionBarriers(t *testing.T) {
	ctx := t.Context()
	for stop := 1; stop <= 8; stop++ {
		a, r, o := opened(t, 3, true)
		must(t, r.Transfer(ctx, o.Binding, o, a, nil))
		r.Now = func() time.Time { return time.Now().Add(2 * partialLifetime) }
		r.Disk = &barrierDisk{failAt: stop}
		if err := r.CollectSynthetic(ctx, o.Binding, o); !errors.Is(err, io.ErrClosedPipe) {
			t.Fatal(stop, err)
		}
		r.Disk = testDisk()
		r.Now = nil // A persisted fence must survive a clock rollback.
		if err := r.Transfer(ctx, o.Binding, o, a, nil); !errors.Is(err, ErrState) {
			t.Fatal("resumed an expiring transfer", err)
		}
		must(t, r.CollectSynthetic(ctx, o.Binding, o))
		assertExpired(t, r, o)
		checkFile(t, filepath.Join(r.Root, o.Target), "old")
		checkFile(t, filepath.Join(a.Root, o.Source), "***")
	}
}

func TestSync2RetentionImportRace(t *testing.T) {
	ctx := t.Context()
	a, b, o := planned(t)
	r := receiverFor(b)
	// A second importer publishes and expires this ID while the original
	// caller is fetching its page. The late loser must discard only its own files.
	_, err := r.Open(ctx, o.Binding, o, func(ctx context.Context, i int64) ([]byte, error) {
		_, e := r.Open(ctx, o.Binding, o, pagesFor(a, o))
		must(t, e)
		collector := r
		collector.Now = func() time.Time { return time.Now().Add(2 * partialLifetime) }
		must(t, collector.CollectSynthetic(ctx, o.Binding, o))
		if u := usage(t, r); u.Pending != 1 || u.Active != 1 {
			t.Fatal(u)
		}
		return pagesFor(a, o)(ctx, i)
	})
	if !errors.Is(err, ErrUnknown) {
		t.Fatal("revived expired ID", err)
	}
	assertExpired(t, r, o)
}

func TestSync2RetentionReusedTarget(t *testing.T) {
	ctx := t.Context()
	a, r, o := prepared(t, 7, false)
	_, err := r.Commit(ctx, o.Binding, o, a)
	must(t, err)
	next, err := a.Plan(ctx, o.Binding, o.Files)
	must(t, err)
	_, err = r.Open(ctx, o.Binding, next.Offer, pagesFor(a, next.Offer))
	must(t, err)
	must(t, r.Transfer(ctx, o.Binding, next.Offer, a, nil))
	r.Now = func() time.Time { return time.Now().Add(2 * receiptLifetime) }
	must(t, r.CollectSynthetic(ctx, o.Binding, o))
	if u := usage(t, r); u.Active != 1 || u.Records != 2 || u.Receipts != 0 || u.Manifests != o.manifestBytes() {
		t.Fatal(u)
	}
	checkFile(t, filepath.Join(r.Root, o.Target), "*******")
	checkFile(t, privateFile(t, r.PlanStore, 1, "previous"), "*******")
	checkFile(t, privateFile(t, r.PlanStore, 1, "data"), "*******")
	st, err := r.Resume(ctx, o.Binding, next.Offer, a, nil)
	must(t, err)
	if st.ReusedBytes != 7 {
		t.Fatal(st)
	}
}

func TestSync2RetentionDetachedFence(t *testing.T) {
	a, r, o, now := retentionFixture(t)
	ctx := t.Context()
	must(t, r.Transfer(ctx, o.Binding, o, a, nil))
	*now = now.Add(partialLifetime)
	part := partPath(t, r)
	pin := privateFile(t, r.PlanStore, 0, "data")
	progress := privateFile(t, r.PlanStore, 0, "progress")
	r.Disk = stopCleanup{path: part, stop: func() { copyOver(t, progress) }}
	if err := r.CollectSynthetic(ctx, o.Binding, o); !errors.Is(err, ErrIntegrity) {
		t.Fatal(err)
	}
	checkFile(t, pin, "source")
	r.Disk = testDisk()
	must(t, os.Rename(progress+".old", progress))
	must(t, r.CollectSynthetic(ctx, o.Binding, o))
	assertExpired(t, r, o)
}
