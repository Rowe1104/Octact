//go:build octact_native

package fileresume

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func opened(t *testing.T, size int, existing bool) (PlanStore, Receiver, Offer) {
	t.Helper()
	a, b, files := stores(t)
	b.LocalSourceRoot = a.Root
	must(t, os.WriteFile(filepath.Join(a.Root, files.Source), bytes.Repeat([]byte{42}, size), 0600))
	if existing {
		must(t, os.WriteFile(filepath.Join(b.Root, files.Target), []byte("old"), 0600))
	}
	p, err := a.Plan(t.Context(), testBinding(), files)
	must(t, err)
	o := p.Offer
	_, err = receiverFor(b).Open(t.Context(), o.Binding, o, pagesFor(a, o))
	must(t, err)
	return a, Receiver{PlanStore: b}, o
}

func partPath(t *testing.T, r Receiver) string {
	root, err := r.root(false)
	must(t, err)
	defer root.Close()
	entry, err := r.loadRecord(root, 0)
	must(t, err)
	return filepath.Join(r.Root, entry.part())
}

func TestSync2TransferBoundaries(t *testing.T) {
	for _, n := range []int{0, 1, sliceSize - 1, sliceSize, sliceSize + 1, BlockSize - 1, BlockSize, BlockSize + 1} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			ctx := t.Context()
			a, r, o := opened(t, n, true)
			dst := filepath.Join(r.Root, o.Target)
			if n != 0 && !errors.Is(r.Prepare(ctx, o.Binding, o, a), ErrState) {
				t.Fatal("early Prepare")
			}
			var got int64
			must(t, r.Transfer(ctx, o.Binding, o, a, func(_ context.Context, d Durable) error { got += d.Bytes; return nil }))
			if got != int64(n) {
				t.Fatal(got)
			}
			must(t, r.Prepare(ctx, o.Binding, o, a))
			st, err := r.Resume(ctx, o.Binding, o, a, nil)
			must(t, err)
			if st.Phase != Prepared || st.ReusedBytes != int64(n) || st.MissingBytes != 0 {
				t.Fatal(st)
			}
			part := partPath(t, r)
			if filepath.Dir(part) != filepath.Dir(dst) {
				t.Fatal("different directory")
			}
			checkFile(t, dst, "old")
			must(t, r.Cancel(ctx, o.Binding, o))
			must(t, r.Cancel(ctx, o.Binding, o))
			checkFile(t, dst, "old")
			if _, err := os.Lstat(part); !os.IsNotExist(err) {
				t.Fatal(err)
			}
			st, err = r.Resume(ctx, o.Binding, o, nil, nil)
			must(t, err)
			if st.Phase != Cancelled || !errors.Is(r.Transfer(ctx, o.Binding, o, a, nil), ErrState) {
				t.Fatal("resurrected cancelled plan")
			}
			again, err := r.Open(ctx, o.Binding, o, nil)
			must(t, err)
			if again.Phase != Cancelled {
				t.Fatal(again.Phase)
			}
			x := o
			x.ID[0] ^= 1
			_, err = r.Open(ctx, x.Binding, x, pagesFor(a, o))
			must(t, err)
		})
	}
}

type alteredSource struct {
	PlanStore
	send func(Credit, io.Writer) error
}

func (a alteredSource) Send(_ context.Context, _ Binding, _ Offer, c Credit, w io.Writer) error {
	return a.send(c, w)
}

func TestSync2Backpressure(t *testing.T) {
	a, r, o := opened(t, window*BlockSize+1, false)
	ctx := t.Context()
	paused, cancel := context.WithCancel(ctx)
	defer cancel()
	var first Durable
	err := r.Transfer(paused, o.Binding, o, a, func(_ context.Context, d Durable) error {
		if d.Count != window || d.Bytes != window*BlockSize || first != (Durable{}) {
			t.Fatal("credit overflow")
		}
		first = d
		if err := r.Cancel(ctx, o.Binding, o); !errors.Is(err, ErrBusy) {
			t.Fatal("unlocked during ACK", err)
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	st, err := r.Resume(ctx, o.Binding, o, a, nil)
	must(t, err)
	if st.ReusedBytes != window*BlockSize || st.MissingBytes != 1 {
		t.Fatal(st)
	}
	c := first.Credit
	b := o.Binding
	b.Generation++
	renewed := o
	renewed.Binding = b
	if !errors.Is(c.Accept(ctx, b, o, first), ErrBinding) || !errors.Is(c.Accept(ctx, b, renewed, first), ErrBinding) ||
		!errors.Is(c.Accept(paused, o.Binding, o, first), context.Canceled) {
		t.Fatal("late ACK")
	}
	old := first
	old.Token[0] ^= 1
	if !errors.Is(c.Accept(ctx, o.Binding, o, old), ErrBinding) {
		t.Fatal("wrong attempt")
	}
	must(t, c.Accept(ctx, o.Binding, o, first))
	if !errors.Is(c.Accept(ctx, o.Binding, o, first), ErrBinding) {
		t.Fatal("duplicate ACK")
	}
	for _, span := range []BlockRange{{0, 0}, {0, window + 1}, {-1, 1}, {math.MaxInt64, 1}, {0, math.MaxInt64}, {8, 2}} {
		bad := first.Credit
		bad.BlockRange = span
		if !errors.Is(a.Send(ctx, o.Binding, o, bad, io.Discard), ErrBinding) {
			t.Fatal(span)
		}
	}
}

func TestSync2InterruptedBody(t *testing.T) {
	ctx := t.Context()
	a, r, o := opened(t, 7, false)
	for _, mode := range []string{"overrun", "truncated", "wrong hash", "disconnect", "pause"} {
		t.Run(mode, func(t *testing.T) {
			attempt, cancel := context.WithCancel(ctx)
			defer cancel()
			src := alteredSource{a, func(_ Credit, w io.Writer) error {
				switch mode {
				case "overrun":
					_, _ = w.Write(make([]byte, 8))
				case "truncated":
					_, _ = w.Write([]byte{42})
				case "wrong hash":
					_, _ = w.Write(make([]byte, 7))
				case "disconnect":
					_, _ = w.Write([]byte{42})
					return io.ErrClosedPipe
				case "pause":
					cancel()
					_, _ = w.Write([]byte{42})
				}
				return nil
			}}
			if err := r.Transfer(attempt, o.Binding, o, src, func(context.Context, Durable) error { t.Fatal("false ACK"); return nil }); err == nil {
				t.Fatal(mode)
			}
			st, err := r.Resume(ctx, o.Binding, o, a, nil)
			must(t, err)
			if st.ReusedBytes != 0 || st.MissingBytes != 7 {
				t.Fatal(st)
			}
		})
	}
	must(t, r.Transfer(ctx, o.Binding, o, a, nil))
	must(t, r.Prepare(ctx, o.Binding, o, a))
}

func TestSync2Repair(t *testing.T) {
	ctx := t.Context()
	a, r, o := opened(t, 4*BlockSize+5, false)
	must(t, r.Transfer(ctx, o.Binding, o, a, nil))
	must(t, r.Prepare(ctx, o.Binding, o, a))
	path := partPath(t, r)
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	must(t, err)
	for _, i := range []int64{0, 2} {
		_, err = f.WriteAt([]byte{0}, i*BlockSize)
		must(t, err)
	}
	must(t, f.Truncate(4*BlockSize+4))
	must(t, finish(f, nil))
	if !errors.Is(r.Prepare(ctx, o.Binding, o, a), ErrIntegrity) {
		t.Fatal("corrupt Prepared")
	}
	var holes []BlockRange
	st, err := r.Resume(ctx, o.Binding, o, a, func(r BlockRange) error { holes = append(holes, r); return nil })
	must(t, err)
	if st.Phase != Receiving || st.MissingBytes != 2*BlockSize+5 || !reflect.DeepEqual(holes, []BlockRange{{0, 1}, {2, 1}, {4, 1}}) {
		t.Fatal(st, holes)
	}
	broken := r
	broken.io.sync = func(f *os.File) error {
		if filepath.Base(f.Name()) == "data" {
			return io.ErrClosedPipe
		}
		return f.Sync()
	}
	if err = broken.Transfer(ctx, o.Binding, o, a, nil); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	resumed, err := r.Resume(ctx, o.Binding, o, a, nil)
	must(t, err)
	if resumed != st {
		t.Fatal("failed repair got credit", resumed)
	}
	var sent []BlockRange
	must(t, r.Transfer(ctx, o.Binding, o, a, func(_ context.Context, d Durable) error { sent = append(sent, d.BlockRange); return nil }))
	if !reflect.DeepEqual(sent, holes) {
		t.Fatal(sent)
	}
	must(t, r.Prepare(ctx, o.Binding, o, a))
}

func TestSync2DurabilityOrder(t *testing.T) {
	for _, failure := range []string{"short data", "short log", "sync data", "sync log", "late", "none"} {
		t.Run(failure, func(t *testing.T) {
			ctx := t.Context()
			a, r, o := opened(t, 7, false)
			// First create the zero-frontier checkpoint.
			if err := r.Transfer(ctx, o.Binding, o, alteredSource{a, func(Credit, io.Writer) error { return io.EOF }}, nil); !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			attempt, cancel := context.WithCancel(ctx)
			defer cancel()
			var order []string
			kind := func(f *os.File) string {
				if filepath.Base(f.Name()) == "data" {
					return "data"
				}
				return "log"
			}
			r.io.writeAt = func(f *os.File, b []byte, off int64) (int, error) {
				order = append(order, "write "+kind(f))
				if failure == "short "+kind(f) {
					b = b[:len(b)-1]
				}
				return f.WriteAt(b, off)
			}
			r.io.sync = func(f *os.File) error {
				order = append(order, "sync "+kind(f))
				if failure == "sync "+kind(f) {
					return io.ErrClosedPipe
				}
				if failure == "late" && kind(f) == "log" {
					cancel()
				}
				return f.Sync()
			}
			err := r.Transfer(attempt, o.Binding, o, a, func(context.Context, Durable) error { order = append(order, "ACK"); return nil })
			st, queryErr := r.Resume(ctx, o.Binding, o, a, nil)
			must(t, queryErr)
			if failure == "none" {
				must(t, err)
				if st.ReusedBytes != 7 || !reflect.DeepEqual(order, []string{"write data", "sync data", "write log", "sync log", "ACK"}) {
					t.Fatal(st, order)
				}
			} else {
				want := io.ErrClosedPipe
				switch failure {
				case "short data", "short log":
					want = io.ErrShortWrite
				case "late":
					want = context.Canceled
				}
				if !errors.Is(err, want) || st.ReusedBytes != 0 || len(order) == 0 || order[len(order)-1] == "ACK" {
					t.Fatal(err, st, order)
				}
			}
			t.Log(order)
		})
	}
}
