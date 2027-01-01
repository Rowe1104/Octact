//go:build octact_native

package fileresume

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"octact/platform/syncdisk"
)

type capacityDisk struct {
	syncdisk.Disk
	free, total uint64
	sparse      bool
}

func (d *capacityDisk) Space(string) (uint64, uint64, error) { return d.free, d.total, nil }
func (d *capacityDisk) Allocated(*os.File) (uint64, error) {
	if d.sparse {
		return 0, nil
	}
	// Deterministic for tiny resident files on filesystems reporting zero
	// allocation. Other fixtures exercise the real host adapter.
	return 1 << 40, nil
}

func usage(t *testing.T, s Receiver) Usage {
	t.Helper()
	u, err := s.Usage(t.Context())
	must(t, err)
	return u
}

func TestSync2QuotaProcesses(t *testing.T) {
	ctx := t.Context()
	a, b, o := planned(t)
	var cmds []*exec.Cmd
	var offers []Offer
	for i := range 6 {
		files := o.Files
		files.Target = fmt.Sprintf("副本 %d Ω", i)
		p, err := a.Plan(ctx, o.Binding, files)
		must(t, err)
		offers = append(offers, p.Offer)
		cmds = append(cmds, childCommand(t, a, b, p.Offer))
	}
	for _, cmd := range cmds {
		must(t, cmd.Start())
	}
	var winners []Offer
	for i, cmd := range cmds {
		var exit *exec.ExitError
		if !errors.As(cmd.Wait(), &exit) {
			t.Fatal("unexpected exit")
		}
		o := offers[i]
		st, err := b.Query(ctx, o.Binding, o.ID)
		switch exit.ExitCode() {
		case 23:
			if err != nil || st.Offer != o {
				t.Fatal("missing reservation", err)
			}
			winners = append(winners, o)
		case 24:
			if !errors.Is(err, ErrNoPlan) {
				t.Fatal("loser published")
			}
		default:
			t.Fatalf("child exited %d", exit.ExitCode())
		}
	}
	r := receiverFor(b)
	u := usage(t, r)
	if len(winners) != 2 || u.Active != 2 || u.Records != 2 || u.Pending != 0 || u.Staging != uint64(2*o.Version.Size) || u.Reserved != u.Staging+2*metadataAllowance {
		t.Fatal(winners, u)
	}
	t.Logf("published=%d contenders=%d after process exit %+v", len(winners), len(cmds), u)
	for _, o := range winners {
		must(t, r.Cancel(ctx, o.Binding, o))
	}
	if u := usage(t, r); u.Records != 2 || u.Reserved != 0 || u.Active != 0 || u.Manifests != 0 {
		t.Fatal(u)
	}
}

func TestSync2QuotaSpace(t *testing.T) {
	ctx := t.Context()
	a, b, o := planned(t)
	d := &capacityDisk{total: 100 << 30}
	r := receiverFor(b)
	r.Disk = d
	budget := uint64(o.Version.Size) + metadataAllowance + o.manifestBytes()
	d.free = d.total/50 + budget - 1
	never := func(context.Context, int64) ([]byte, error) {
		t.Fatal("requested a page without space")
		return nil, nil
	}
	if _, err := r.Open(ctx, o.Binding, o, never); !errors.Is(err, ErrSpace) {
		t.Fatal(err)
	}
	d.free++
	_, err := r.Open(ctx, o.Binding, o, func(ctx context.Context, i int64) ([]byte, error) {
		u := usage(t, r)
		if u.Pending != 1 || u.Records != 0 || u.Reserved != budget {
			t.Fatal(u)
		}
		return pagesFor(a, o)(ctx, i)
	})
	must(t, err)
	x := o
	x.Target = "不同的目标"
	x.ID[0] ^= 1
	d.free += usage(t, r).Reserved - 1
	if _, err = r.Open(ctx, x.Binding, x, never); !errors.Is(err, ErrSpace) {
		t.Fatal("ignored first task", err)
	}
	d.free++
	_, err = r.Open(ctx, x.Binding, x, pagesFor(a, o))
	must(t, err)
	d.free = d.total/50 + usage(t, r).Reserved - 1
	if err = r.Transfer(ctx, o.Binding, o, a, nil); !errors.Is(err, ErrSpace) {
		t.Fatal("granted credit", err)
	}
	if _, err = os.Lstat(partPath(t, r)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	must(t, r.Cancel(ctx, x.Binding, x))
	must(t, r.Transfer(ctx, o.Binding, o, a, nil))
	before := usage(t, r)
	if before.Allocated != uint64(o.Version.Size) || before.Reserved != metadataAllowance {
		t.Fatal(before)
	}
	d.sparse = true
	if u := usage(t, r); u.Allocated != 0 || u.Reserved != metadataAllowance+uint64(o.Version.Size) {
		t.Fatal("credited logical length", u)
	}
	d.free = d.total/50 + metadataAllowance
	if err = r.Prepare(ctx, o.Binding, o, a); !errors.Is(err, ErrSpace) {
		t.Fatal(err)
	}
	d.sparse = false
	must(t, r.Prepare(ctx, o.Binding, o, a))
	_, err = r.Commit(ctx, o.Binding, o, a)
	must(t, err)
	if u := usage(t, r); u.Receipts != 1 || u.Active != 0 || u.Reserved != 0 || u.Manifests != o.manifestBytes() {
		t.Fatal(u)
	}
}

func TestSync2QuotaCreditStop(t *testing.T) {
	ctx := t.Context()
	a, r, o := opened(t, window*BlockSize+1, false)
	d := &capacityDisk{free: 2 << 30, total: 3 << 30}
	r.Disk = d
	calls := 0
	src := alteredSource{a, func(c Credit, w io.Writer) error {
		calls++
		if calls > 1 {
			t.Fatal("sent after space loss")
		}
		return a.Send(ctx, o.Binding, o, c, w)
	}}
	err := r.Transfer(ctx, o.Binding, o, src, func(context.Context, Durable) error { d.free = 1 << 30; return nil })
	if !errors.Is(err, ErrSpace) || calls != 1 {
		t.Fatal(calls, err)
	}
	r = receiverFor(r.PlanStore)
	r.Disk = testDisk()
	st, err := r.Resume(ctx, o.Binding, o, a, nil)
	must(t, err)
	if st.MissingBytes != 1 {
		t.Fatal(st)
	}
	must(t, r.Transfer(ctx, o.Binding, o, a, nil))
	data := privateFile(t, r.PlanStore, 0, "data")
	must(t, os.Truncate(data, 1))
	if u := usage(t, r); u.Allocated > 1 || u.Reserved < uint64(o.Version.Size-1)+metadataAllowance {
		t.Fatal(u)
	}
	must(t, os.Remove(filepath.Join(r.Root, slot(0))))
	if _, err := r.Usage(ctx); !errors.Is(err, ErrIntegrity) {
		t.Fatal("lost journal tail", err)
	}
	if _, err := r.Open(ctx, o.Binding, o, nil); !errors.Is(err, ErrIntegrity) {
		t.Fatal("lost tail replay", err)
	}
}

func TestSync2QuotaLimits(t *testing.T) {
	o := Offer{Version: version{Size: 1}}
	for _, u := range []Usage{{Records: maxTasks}, {Manifests: maxManifests}, {Staging: maxStaging}} {
		if err := u.add(o, true, 0); err == nil {
			t.Fatal("limit ignored", u)
		}
	}
}

func TestSync2QuotaRepair(t *testing.T) {
	ctx := t.Context()
	a, r, o := opened(t, 7, false)
	must(t, r.Transfer(ctx, o.Binding, o, a, nil))
	rewrite(t, partPath(t, r), "changed")
	d := &capacityDisk{total: 3 << 30, free: 1<<30 + metadataAllowance + 6}
	r.Disk = d
	if err := r.Transfer(ctx, o.Binding, o, a, nil); !errors.Is(err, ErrSpace) {
		t.Fatal(err)
	}
	if u := usage(t, r); u.Reserved != metadataAllowance+7 {
		t.Fatal(u)
	}
	checkFile(t, partPath(t, r), "changed")
	d.free++
	must(t, r.Transfer(ctx, o.Binding, o, a, nil))
	checkFile(t, partPath(t, r), "*******")
}
