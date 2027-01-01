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
	"testing"
	"time"

	"octact/platform/syncdisk"
)

// Inject at the real filesystem boundaries without a production crash switch.
type commitDisk struct {
	syncdisk.Disk
	hook      func(string) error
	moves     int
	published bool
}

func (d *commitDisk) Checkpoint(dir *os.File, from, to string) error {
	if d.moves == 0 {
		if err := d.hook("before intent"); err != nil {
			return err
		}
	}
	if d.moves == 2 {
		if err := d.hook("after unlink"); err != nil {
			return err
		}
	}
	if err := d.Disk.Checkpoint(dir, from, to); err != nil {
		return err
	}
	d.moves++
	return nil
}

func (d *commitDisk) SyncDir(dir *os.File) error {
	if err := d.Disk.SyncDir(dir); err != nil {
		return err
	}
	switch d.moves {
	case 1:
		if d.published {
			return d.hook("destination sync")
		}
		return d.hook("after intent")
	case 2:
		return d.hook("after receipt")
	case 3:
		return d.hook("after release")
	}
	return nil
}

func (d *commitDisk) Publish(dir *os.File, from, to string) error {
	if err := d.hook("before rename"); err != nil {
		return err
	}
	if err := d.Disk.Publish(dir, from, to); err != nil {
		return err
	}
	d.published = true
	return d.hook("after rename")
}

func TestSync2CommitChild(t *testing.T) {
	stop := os.Getenv("OCTACT_SYNC2_COMMIT_STOP")
	if stop == "" {
		t.Skip("commit subprocess only")
	}
	var c childOpen
	must(t, json.NewDecoder(os.Stdin).Decode(&c))
	disk := &commitDisk{hook: func(stage string) error {
		if stage == stop {
			os.Exit(29)
		}
		return nil
	}}
	c.Sender.Disk, c.Receiver.Disk = testDisk(), disk
	r := Receiver{PlanStore: c.Receiver}
	_, err := r.Commit(t.Context(), c.Offer.Binding, c.Offer, c.Sender)
	must(t, err)
	t.Fatal("missed crash point", stop)
}

func crashCommit(t *testing.T, a PlanStore, r Receiver, o Offer, stop string) {
	t.Helper()
	start := time.Now()
	data, err := json.Marshal(childOpen{a, r.PlanStore, o})
	must(t, err)
	exe, err := os.Executable()
	must(t, err)
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestSync2CommitChild$")
	cmd.Env = append(os.Environ(), "OCTACT_SYNC2_COMMIT_STOP="+stop)
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 29 {
		t.Fatalf("child %s: %v %s", stop, err, out)
	}
	t.Logf("commit child exited %s without reply in %s", stop, time.Since(start))
}

func prepared(t *testing.T, size int, exists bool) (PlanStore, Receiver, Offer) {
	t.Helper()
	a, r, o := opened(t, size, exists)
	must(t, r.Transfer(t.Context(), o.Binding, o, a, nil))
	must(t, r.Prepare(t.Context(), o.Binding, o, a))
	return a, r, o
}

func queryReceipt(t *testing.T, r Receiver, o Offer, repaired uint64) Receipt {
	t.Helper()
	q, err := r.Query(t.Context(), o.Binding, o.ID)
	must(t, err)
	plan, err := planHash(o)
	must(t, err)
	if q.Phase != Committed || q.Offer != o || q.Receipt == nil {
		t.Fatal("missing receipt", q.Phase)
	}
	got := *q.Receipt
	if got.ID != o.ID || got.Plan != plan || got.Target.SHA256 != o.Version.SHA256 ||
		got.Target.Size != o.Version.Size || got.FileID == [2]uint64{} || got.Blocks != o.Blocks() || got.RepairedBytes != repaired {
		t.Fatal("incorrect receipt", got)
	}
	return got
}

func TestSync2CommitProcesses(t *testing.T) {
	for _, stage := range []string{"before intent", "after intent", "after rename", "after receipt", "after unlink", "after release"} {
		t.Run(stage, func(t *testing.T) {
			ctx := t.Context()
			a, r, o := prepared(t, 7, false)
			dst := filepath.Join(r.Root, o.Target)
			part := partPath(t, r)
			pin := privateFile(t, r.PlanStore, 0, "data")
			crashCommit(t, a, r, o, stage)
			revoked := o.Binding
			revoked.Generation++
			if _, err := r.Query(ctx, revoked, o.ID); !errors.Is(err, ErrBinding) {
				t.Fatal("revoked query", err)
			}
			if stage != "before intent" && stage != "after release" {
				if q, err := r.PlanStore.Query(ctx, o.Binding, o.ID); !errors.Is(err, ErrUnknown) || q.Receipt != nil {
					t.Fatal("read-only lookup resolved pending commit", q, err)
				}
				if _, err := r.Commit(ctx, o.Binding, o, nil); !errors.Is(err, ErrUnknown) {
					t.Fatal("reopened pending commit", err)
				}
			}
			if stage == "before intent" || stage == "after intent" {
				q, err := r.Query(ctx, o.Binding, o.ID)
				must(t, err)
				want := Prepared
				if stage == "after intent" {
					want = Unpublished
					if _, err := r.Commit(ctx, o.Binding, o, a); !errors.Is(err, ErrState) {
						t.Fatal("replayed intent", err)
					}
				}
				if q.Phase != want || q.Receipt != nil {
					t.Fatal(q)
				}
				if _, err := os.Lstat(dst); !os.IsNotExist(err) {
					t.Fatal("unexpected publication", err)
				}
				checkFile(t, part, "*******")
				must(t, r.Cancel(ctx, o.Binding, o))
				return
			}
			must(t, os.Remove(filepath.Join(a.Root, o.Source)))
			if stage != "after rename" {
				// A receipt is historical even if the file changed before Query.
				rewrite(t, dst, "changed")
				must(t, os.WriteFile(part, []byte("foreign"), 0600))
			}
			got := queryReceipt(t, r, o, 0)
			if _, err := os.Lstat(pin); !os.IsNotExist(err) {
				t.Fatal("private data retained", err)
			}
			if stage == "after rename" {
				checkFile(t, dst, "*******")
				rewrite(t, dst, "changed")
			} else {
				checkFile(t, part, "foreign")
			}
			if second := queryReceipt(t, r, o, 0); second != got {
				t.Fatal("receipt changed")
			}
			if _, err := r.Commit(ctx, o.Binding, o, nil); !errors.Is(err, ErrState) ||
				!errors.Is(r.Cancel(ctx, o.Binding, o), ErrState) || !errors.Is(r.Transfer(ctx, o.Binding, o, nil, nil), ErrState) ||
				!errors.Is(r.Prepare(ctx, o.Binding, o, nil), ErrState) {
				t.Fatal("reopened terminal task")
			}
			q, err := r.Open(ctx, o.Binding, o, nil)
			must(t, err)
			if q.Receipt == nil || *q.Receipt != got {
				t.Fatal("lost receipt on duplicate Open")
			}
			checkFile(t, dst, "changed")
			must(t, os.Remove(dst))
			must(t, os.WriteFile(filepath.Join(a.Root, o.Source), []byte("new"), 0600))
			p, err := a.Plan(ctx, o.Binding, o.Files)
			must(t, err)
			_, err = r.Open(ctx, p.Offer.Binding, p.Offer, pagesFor(a, p.Offer))
			must(t, err)
			must(t, r.Cancel(ctx, p.Offer.Binding, p.Offer))
		})
	}
}

func TestSync2CommitUnknown(t *testing.T) {
	for _, change := range []string{"same bytes", "same bytes and pin", "changed body", "changed time", "symlink", "hardlink", "foreign part", "lost target", "lost pin"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			a, r, o := prepared(t, 7, false)
			dst := filepath.Join(r.Root, o.Target)
			part := partPath(t, r)
			pin := privateFile(t, r.PlanStore, 0, "data")
			crashCommit(t, a, r, o, "after rename")
			info, err := os.Stat(dst)
			must(t, err)
			switch change {
			case "same bytes", "same bytes and pin":
				must(t, os.Rename(dst, dst+".old"))
				must(t, os.WriteFile(dst, []byte("*******"), 0600))
				must(t, os.Chtimes(dst, info.ModTime(), info.ModTime()))
				if change == "same bytes and pin" {
					must(t, os.Remove(pin))
					must(t, os.Link(dst, pin))
				}
			case "changed body":
				rewrite(t, dst, "changed")
			case "changed time":
				must(t, os.Chtimes(dst, info.ModTime(), info.ModTime().Add(time.Hour)))
			case "symlink":
				must(t, os.Remove(dst))
				if err := os.Symlink(pin, dst); err != nil {
					t.Skip(err)
				}
			case "hardlink":
				must(t, os.Link(dst, dst+".extra"))
			case "foreign part":
				must(t, os.WriteFile(part, []byte("foreign"), 0600))
			case "lost target":
				must(t, os.Remove(dst))
			case "lost pin":
				must(t, os.Remove(pin))
			}
			for range 2 {
				if q, err := r.Query(ctx, o.Binding, o.ID); !errors.Is(err, ErrUnknown) || q.Receipt != nil {
					t.Fatal("false receipt", q, err)
				}
				if _, err := r.Commit(ctx, o.Binding, o, a); !errors.Is(err, ErrUnknown) ||
					!errors.Is(r.Cancel(ctx, o.Binding, o), ErrState) || !errors.Is(r.Transfer(ctx, o.Binding, o, a, nil), ErrState) {
					t.Fatal("unsafe retry", err)
				}
			}
			next := o
			next.ID[0] ^= 1
			if _, err := r.Open(ctx, next.Binding, next, nil); !errors.Is(err, ErrBusy) {
				t.Fatal("unknown released reservation", err)
			}
			if change == "foreign part" {
				checkFile(t, part, "foreign")
			}
			if change == "lost target" {
				if _, err := os.Lstat(dst); !os.IsNotExist(err) {
					t.Fatal("recreated target", err)
				}
			} else if change == "changed body" {
				checkFile(t, dst, "changed")
			} else {
				checkFile(t, dst, "*******")
			}
		})
	}
}

func TestSync2CommitRace(t *testing.T) {
	ctx := t.Context()
	a, r, o := prepared(t, 7, false)
	dst := filepath.Join(r.Root, o.Target)
	disk := &commitDisk{hook: func(stage string) error {
		if stage == "before rename" {
			if _, err := r.Query(ctx, o.Binding, o.ID); !errors.Is(err, ErrBusy) {
				t.Fatal("unlocked commit", err)
			}
			must(t, os.WriteFile(dst, []byte("concurrent"), 0600))
		}
		return nil
	}}
	r.Disk = disk
	if _, err := r.Commit(ctx, o.Binding, o, a); !errors.Is(err, ErrUnknown) || disk.published {
		t.Fatal("nonexclusive rename", err)
	}
	checkFile(t, dst, "concurrent")
	q, err := r.Query(ctx, o.Binding, o.ID)
	must(t, err)
	if q.Phase != Unpublished {
		t.Fatal(q.Phase)
	}
	if err := r.Cancel(ctx, o.Binding, o); !errors.Is(err, ErrTarget) {
		t.Fatal("ignored concurrent target", err)
	}
	checkFile(t, dst, "concurrent")
	must(t, os.Rename(dst, dst+".other"))
	must(t, r.Cancel(ctx, o.Binding, o))
	checkFile(t, dst+".other", "concurrent")
}

func TestSync2CommitErrors(t *testing.T) {
	for _, mode := range []string{"replacement", "source", "staging", "revoke", "cancel", "late revoke", "late source", "sync", "receipt sync", "receipt barrier", "release barrier"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			a, r, o := prepared(t, 7, mode == "replacement")
			src := filepath.Join(a.Root, o.Source)
			dst := filepath.Join(r.Root, o.Target)
			want := ErrUnknown
			phase := Prepared
			b := o.Binding
			disk := &commitDisk{hook: func(stage string) error {
				switch {
				case mode == "late revoke" && stage == "after intent":
					cancel()
				case mode == "late source" && stage == "after intent":
					rewrite(t, src, "updated")
				case mode == "sync" && stage == "destination sync",
					mode == "receipt barrier" && stage == "after receipt",
					mode == "release barrier" && stage == "after release":
					return io.ErrClosedPipe
				}
				return nil
			}}
			switch mode {
			case "replacement":
				want = ErrReplaceUnsupported
			case "source":
				rewrite(t, src, "updated")
				want = ErrSource
			case "staging":
				rewrite(t, partPath(t, r), "updated")
				want = ErrIntegrity
			case "revoke":
				b.Generation++
				want = ErrBinding
			case "cancel":
				must(t, r.Cancel(ctx, b, o))
				want, phase = ErrState, Cancelled
			case "late revoke", "late source":
				phase = Unpublished
			default:
				phase = Committed
				if mode == "receipt sync" {
					r.io.sync = func(f *os.File) error {
						if disk.published {
							return io.ErrClosedPipe
						}
						return f.Sync()
					}
				}
			}
			r.Disk = disk
			if receipt, err := r.Commit(ctx, b, o, a); !errors.Is(err, want) || receipt != (Receipt{}) {
				t.Fatal("unexpected result", receipt, err)
			}
			r.Disk, r.io = syncdisk.Disk{}, diskWrites{}
			if phase == Committed {
				queryReceipt(t, r, o, 0)
				checkFile(t, dst, "*******")
				return
			}
			q, err := r.Query(t.Context(), o.Binding, o.ID)
			must(t, err)
			if q.Phase != phase || q.Receipt != nil {
				t.Fatal(q)
			}
			if mode == "replacement" {
				checkFile(t, dst, "old")
			} else if _, err := os.Lstat(dst); !os.IsNotExist(err) {
				t.Fatal("unexpected target", err)
			}
		})
	}
}

func TestSync2CommitEmpty(t *testing.T) {
	a, r, o := prepared(t, 0, false)
	receipt, err := r.Commit(t.Context(), o.Binding, o, a)
	must(t, err)
	if got := queryReceipt(t, r, o, 0); got != receipt {
		t.Fatal("different receipt")
	}
	checkFile(t, filepath.Join(r.Root, o.Target), "")
}

func TestSync2CommitPinOwnership(t *testing.T) {
	for _, when := range []string{"prepared", "receipted"} {
		t.Run(when, func(t *testing.T) {
			ctx := t.Context()
			a, r, o := prepared(t, 7, false)
			pin := privateFile(t, r.PlanStore, 0, "data")
			part := partPath(t, r)
			dst := filepath.Join(r.Root, o.Target)
			info, err := os.Stat(pin)
			must(t, err)
			if when == "receipted" {
				crashCommit(t, a, r, o, "after receipt")
			} else {
				must(t, os.Rename(part, part+".old"))
			}
			must(t, os.Remove(pin))
			must(t, os.WriteFile(pin, []byte("*******"), 0600))
			must(t, os.Chtimes(pin, info.ModTime(), info.ModTime()))
			must(t, os.Link(pin, part))
			if when == "prepared" {
				if _, err := r.Commit(ctx, o.Binding, o, a); !errors.Is(err, ErrIntegrity) {
					t.Fatal("committed foreign file", err)
				}
				if err := r.Cancel(ctx, o.Binding, o); !errors.Is(err, ErrIntegrity) {
					t.Fatal("cancelled foreign file", err)
				}
				if _, err := os.Lstat(dst); !os.IsNotExist(err) {
					t.Fatal("unexpected destination", err)
				}
			} else {
				if q, err := r.Query(ctx, o.Binding, o.ID); !errors.Is(err, ErrIntegrity) || q.Receipt != nil {
					t.Fatal("ignored foreign pin", err)
				}
				checkFile(t, dst, "*******")
			}
			checkFile(t, part, "*******")
			checkFile(t, pin, "*******")
		})
	}
}

func TestSync2CommitBinding(t *testing.T) {
	ctx := t.Context()
	a, r, o := prepared(t, 7, false)
	for _, change := range []func(*Offer){
		func(x *Offer) { x.Generation++ },
		func(x *Offer) { x.Sender[1]++ },
		func(x *Offer) { x.Receiver[1]++ },
		func(x *Offer) { x.Pull = !x.Pull },
		func(x *Offer) { x.Target += "x" },
		func(x *Offer) { x.Replace = !x.Replace },
		func(x *Offer) { x.Version.Modified = x.Version.Modified.Add(time.Second) },
	} {
		x := o
		change(&x)
		if _, err := r.Commit(ctx, x.Binding, x, a); !errors.Is(err, ErrBinding) {
			t.Fatal("changed plan accepted", err)
		}
		if x.Binding != o.Binding {
			if _, err := r.Query(ctx, x.Binding, x.ID); !errors.Is(err, ErrBinding) {
				t.Fatal("changed binding accepted", err)
			}
		}
	}
	got, err := r.Commit(ctx, o.Binding, o, a)
	must(t, err)
	if got != queryReceipt(t, r, o, 0) {
		t.Fatal("lost receipt")
	}
	must(t, os.WriteFile(privateFile(t, r.PlanStore, 0, "progress"), []byte("damaged"), 0600))
	if q, err := r.Query(ctx, o.Binding, o.ID); !errors.Is(err, ErrIntegrity) || q.Receipt != nil {
		t.Fatal("accepted corrupt receipt", err)
	}
	checkFile(t, filepath.Join(r.Root, o.Target), "*******")
}

func TestSync2CommitPreparedBinding(t *testing.T) {
	for _, field := range []string{"plan", "version", "identity"} {
		t.Run(field, func(t *testing.T) {
			ctx := t.Context()
			a, r, o := prepared(t, 7, false)
			// Even an internally checksummed snapshot must still match
			// the immutable offer and the original staging identity.
			must(t, r.run(ctx, o.Binding, o, func(task *receiveTask) error {
				switch field {
				case "plan":
					task.p.Plan[0] ^= 1
				case "version":
					task.p.Staged.SHA256[0] ^= 1
				case "identity":
					task.p.DataID = fileID{}
				}
				f, err := task.files.root.OpenFile(task.files.path("progress"), os.O_WRONLY|os.O_TRUNC, 0)
				if err != nil {
					return err
				}
				return task.writeProgress(f, &task.p, task.io)
			}))
			if _, err := r.Commit(ctx, o.Binding, o, a); !errors.Is(err, ErrIntegrity) {
				t.Fatal("accepted inconsistent checkpoint", err)
			}
			if _, err := os.Lstat(filepath.Join(r.Root, o.Target)); !os.IsNotExist(err) {
				t.Fatal("unexpected target", err)
			}
		})
	}
}

func TestSync2CommitAfterIntent(t *testing.T) {
	for _, change := range []string{"source", "part", "parent", "checkpoint", "target"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			a, r, o := prepared(t, 7, false)
			part := partPath(t, r)
			dst := filepath.Join(r.Root, o.Target)
			progress := privateFile(t, r.PlanStore, 0, "progress")
			disk := &commitDisk{hook: func(stage string) error {
				if stage != "after intent" {
					return nil
				}
				switch change {
				case "source":
					copyOver(t, filepath.Join(a.Root, o.Source))
				case "part":
					copyOver(t, part)
				case "parent":
					parent := filepath.Dir(part)
					must(t, os.Rename(parent, parent+".old"))
					must(t, os.Mkdir(parent, 0700))
					must(t, os.Rename(filepath.Join(parent+".old", filepath.Base(part)), part))
				case "checkpoint":
					copyOver(t, progress)
				case "target":
					must(t, os.WriteFile(dst, []byte("another"), 0600))
				}
				return nil
			}}
			r.Disk = disk
			if got, err := r.Commit(ctx, o.Binding, o, a); !errors.Is(err, ErrUnknown) || got != (Receipt{}) || disk.published {
				t.Fatal("published through conflict", err)
			}
			r.Disk = testDisk()
			q, err := r.Query(ctx, o.Binding, o.ID)
			switch change {
			case "source", "target":
				if err != nil || q.Phase != Unpublished {
					t.Fatal("lost evidence of non-publication", err)
				}
			case "checkpoint":
				if !errors.Is(err, ErrIntegrity) {
					t.Fatal("accepted copied intent", err)
				}
			default:
				if !errors.Is(err, ErrUnknown) {
					t.Fatal("lost uncertainty", err)
				}
			}
			checkFile(t, part, "*******")
			if change == "target" {
				checkFile(t, dst, "another")
			} else if _, err := os.Lstat(dst); !os.IsNotExist(err) {
				t.Fatal("created target", err)
			}
		})
	}
}

func TestSync2CommitCleanup(t *testing.T) {
	for _, change := range []string{"extra link", "foreign pin", "removed target", "replaced target", "revoked"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			a, r, o := prepared(t, 7, false)
			dst := filepath.Join(r.Root, o.Target)
			pin := privateFile(t, r.PlanStore, 0, "data")
			crashCommit(t, a, r, o, "after receipt")
			revoked := o.Binding
			revoked.Generation++
			if _, err := r.Query(ctx, revoked, o.ID); !errors.Is(err, ErrBinding) {
				t.Fatal("unauthorized cleanup", err)
			}
			checkFile(t, pin, "*******")
			switch change {
			case "extra link":
				must(t, os.Link(pin, dst+".extra"))
			case "foreign pin":
				copyOver(t, pin)
			case "removed target", "replaced target":
				must(t, os.Remove(dst))
				if change == "replaced target" {
					must(t, os.WriteFile(dst, []byte("foreign"), 0600))
				}
			case "revoked":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				if _, err := r.Query(cancelled, o.Binding, o.ID); !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
				checkFile(t, pin, "*******")
			}
			if change == "extra link" || change == "foreign pin" {
				if q, err := r.Query(ctx, o.Binding, o.ID); !errors.Is(err, ErrUnknown) || !errors.Is(err, ErrIntegrity) || q.Receipt != nil {
					t.Fatal("released uncertain cleanup", err)
				}
				next := o
				next.ID[0] ^= 1
				if _, err := r.Open(ctx, next.Binding, next, nil); !errors.Is(err, ErrBusy) {
					t.Fatal("reservation lost", err)
				}
				checkFile(t, pin, "*******")
				if change == "extra link" {
					must(t, os.Remove(dst+".extra"))
				} else {
					must(t, os.Rename(pin, pin+".foreign"))
					must(t, os.Rename(pin+".old", pin))
				}
			}
			got := queryReceipt(t, r, o, 0)
			if _, err := os.Lstat(pin); !os.IsNotExist(err) {
				t.Fatal("pin retained", err)
			}
			if q, err := r.PlanStore.Query(ctx, o.Binding, o.ID); err != nil || q.Receipt == nil || *q.Receipt != got {
				t.Fatal("missing historical receipt", err)
			}
			switch change {
			case "removed target":
				if _, err := os.Lstat(dst); !os.IsNotExist(err) {
					t.Fatal("recreated destination", err)
				}
			case "replaced target":
				checkFile(t, dst, "foreign")
			default:
				checkFile(t, dst, "*******")
			}
		})
	}
}
