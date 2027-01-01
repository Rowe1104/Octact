//go:build octact_native

package fileresume

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"octact/platform/syncdisk"
)

type noSpace struct{ syncdisk.Disk }

func (noSpace) Space(string) (uint64, uint64, error) { return 1, 1 << 40, nil }

func TestSync2Conflicts(t *testing.T) {
	for _, change := range []string{"source", "target", "target inside send", "target replaced", "alias", "oversize", "log", "pages", "space", "parent link"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			a, r, o := opened(t, 6, true)
			dst := filepath.Join(r.Root, o.Target)
			src := filepath.Join(a.Root, o.Source)
			part := partPath(t, r)
			if change == "target inside send" {
				s := alteredSource{a, func(c Credit, w io.Writer) error {
					must(t, a.Send(ctx, o.Binding, o, c, w))
					rewrite(t, dst, "new")
					return nil
				}}
				err := r.Transfer(ctx, o.Binding, o, s, func(context.Context, Durable) error { t.Fatal("ACK after target edit"); return nil })
				if !errors.Is(err, ErrTarget) {
					t.Fatal(err)
				}
				checkFile(t, dst, "new")
				return
			}
			must(t, r.Transfer(ctx, o.Binding, o, a, nil))
			want := ErrIntegrity
			switch change {
			case "source":
				rewrite(t, src, "abcdef")
				want = ErrSource
			case "target":
				rewrite(t, dst, "new")
				want = ErrTarget
			case "target replaced":
				must(t, os.Remove(dst))
				must(t, os.WriteFile(dst, []byte("old"), 0600))
				want = ErrTarget
			case "alias":
				must(t, os.Link(part, filepath.Join(r.Root, "alias")))
			case "oversize":
				must(t, os.Truncate(part, 7))
			case "log", "pages":
				name := "progress"
				if change == "pages" {
					name = "pages"
				}
				must(t, os.WriteFile(privateFile(t, r.PlanStore, 0, name), []byte("bad"), 0600))
			case "space":
				r.Disk = noSpace{}
				want = ErrSpace
			case "parent link":
				parent := filepath.Dir(dst)
				must(t, os.Rename(parent, parent+"-moved"))
				if err := os.Symlink(parent+"-moved", parent); err != nil {
					t.Skip(err)
				}
				want = ErrBinding
			}
			if change != "space" {
				if _, err := r.Resume(ctx, o.Binding, o, a, nil); !errors.Is(err, want) {
					t.Fatal("Resume", err)
				}
			}
			if err := r.Transfer(ctx, o.Binding, o, a, nil); !errors.Is(err, want) {
				t.Fatal("Transfer", err)
			}
			if err := r.Prepare(ctx, o.Binding, o, a); !errors.Is(err, want) {
				t.Fatal("Prepare", err)
			}
			if change != "target" {
				checkFile(t, dst, "old")
			}
		})
	}
}

func TestSync2CancelledOwnership(t *testing.T) {
	ctx := t.Context()
	a, r, o := opened(t, 6, true)
	part := partPath(t, r)
	dst := filepath.Join(r.Root, o.Target)
	must(t, os.WriteFile(part, []byte("foreign"), 0600))
	if !errors.Is(r.Transfer(ctx, o.Binding, o, a, nil), ErrIntegrity) {
		t.Fatal("staging collision")
	}
	checkFile(t, part, "foreign")
	must(t, os.Remove(part))
	must(t, r.Transfer(ctx, o.Binding, o, a, nil))
	for _, mutate := range []func(*Offer){
		func(x *Offer) { x.Generation++ },
		func(x *Offer) { x.Sender[1]++ },
		func(x *Offer) { x.Receiver[1]++ },
		func(x *Offer) { x.Pull = !x.Pull },
		func(x *Offer) { x.Target += "x" },
		func(x *Offer) { x.Manifest[1]++ },
	} {
		x := o
		mutate(&x)
		if _, err := r.Resume(ctx, x.Binding, x, a, nil); !errors.Is(err, ErrBinding) {
			t.Fatal(err)
		}
		for _, err := range []error{r.Transfer(ctx, x.Binding, x, a, nil), r.Prepare(ctx, x.Binding, x, a), r.Cancel(ctx, x.Binding, x)} {
			if !errors.Is(err, ErrBinding) {
				t.Fatal(err)
			}
		}
	}
	must(t, os.Remove(part))
	must(t, os.WriteFile(part, []byte("another"), 0600))
	if !errors.Is(r.Cancel(ctx, o.Binding, o), ErrIntegrity) {
		t.Fatal("deleted foreign part")
	}
	checkFile(t, part, "another")
	x := o
	x.ID[1] ^= 1
	if _, err := r.Open(ctx, x.Binding, x, pagesFor(a, o)); !errors.Is(err, ErrBusy) {
		t.Fatal("early release", err)
	}
	if !errors.Is(r.Transfer(ctx, o.Binding, o, a, nil), ErrState) {
		t.Fatal("write while cancelling")
	}
	must(t, os.Remove(part))
	must(t, r.Cancel(ctx, o.Binding, o))
	_, err := r.Open(ctx, x.Binding, x, pagesFor(a, o))
	must(t, err)
	must(t, r.Cancel(ctx, o.Binding, o))
	if _, err := r.Query(ctx, x.Binding, x.ID); err != nil {
		t.Fatal(err)
	}
	checkFile(t, dst, "old")
}

func TestSync2PrepareFailures(t *testing.T) {
	ctx := t.Context()
	for _, stage := range []string{"data", "progress"} {
		t.Run(stage, func(t *testing.T) {
			a, r, o := opened(t, 31, true)
			must(t, r.Transfer(ctx, o.Binding, o, a, nil))
			r.io.sync = func(f *os.File) error {
				if (filepath.Base(f.Name()) == "data") == (stage == "data") {
					return io.ErrClosedPipe
				}
				return f.Sync()
			}
			if !errors.Is(r.Prepare(ctx, o.Binding, o, a), io.ErrClosedPipe) {
				t.Fatal("sync failure ignored")
			}
			st, err := r.Resume(ctx, o.Binding, o, a, nil)
			must(t, err)
			if st.Phase != Receiving || st.MissingBytes != 0 {
				t.Fatal(st)
			}
			checkFile(t, filepath.Join(r.Root, o.Target), "old")
		})
	}
}

// A peer may advertise a whole-file digest inconsistent with its valid
// per-block manifest. Prepare must independently detect that case.
type inconsistentSource struct {
	PlanStore
	original, claimed Offer
}

func (s inconsistentSource) Query(context.Context, Binding, [16]byte) (PlanStatus, error) {
	return PlanStatus{Phase: Planned, Offer: s.claimed}, nil
}
func (s inconsistentSource) Send(ctx context.Context, b Binding, _ Offer, c Credit, w io.Writer) error {
	c.Plan, _ = planHash(s.original)
	return s.PlanStore.Send(ctx, b, s.original, c, w)
}

func TestSync2WholeDigest(t *testing.T) {
	ctx := t.Context()
	a, _, original := opened(t, BlockSize+1, false)
	_, b, _ := stores(t)
	o := original
	o.Version.SHA256[0] ^= 1
	_, err := receiverFor(b).Open(ctx, o.Binding, o, pagesFor(a, original))
	must(t, err)
	r := Receiver{PlanStore: b}
	s := inconsistentSource{a, original, o}
	must(t, r.Transfer(ctx, o.Binding, o, s, nil))
	if !errors.Is(r.Prepare(ctx, o.Binding, o, s), ErrIntegrity) {
		t.Fatal("whole-file digest ignored")
	}
}
