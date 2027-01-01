//go:build octact_native

package fileresume

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"octact/platform/syncdisk"
)

func testBinding() Binding {
	return Binding{Sender: [32]byte{1}, Receiver: [32]byte{2}, Generation: 42, Pull: true}
}

func testDisk() syncdisk.Disk { return syncdisk.Disk{} }

func testStore(t *testing.T) PlanStore {
	t.Helper()
	dir, err := syncdisk.NewPrivateTemp(directory(t), scratchPrefix)
	must(t, err)
	return PlanStore{Root: dir, Disk: testDisk()}
}

func stores(t *testing.T) (PlanStore, PlanStore, Files) {
	t.Helper()
	sender, receiver := testStore(t), testStore(t)
	files := Files{Source: "源 #1 & Ω", Target: "多级 目录/目标 + ✨", Replace: true}
	must(t, os.Mkdir(filepath.Join(receiver.Root, filepath.Dir(files.Target)), 0700))
	return sender, receiver, files
}

func pagesFor(sender PlanStore, o Offer) PageSource {
	return func(ctx context.Context, i int64) ([]byte, error) { return sender.Page(ctx, o.Binding, o.ID, i) }
}

func TestSync2Boundaries(t *testing.T) {
	ctx := t.Context()
	for _, size := range []int{0, 1, sliceSize - 1, sliceSize, sliceSize + 1, BlockSize - 1, BlockSize, BlockSize + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			a, b, files := stores(t)
			data := bytes.Repeat([]byte{0x53}, size)
			must(t, os.WriteFile(filepath.Join(a.Root, files.Source), data, 0600))
			p, err := a.Plan(ctx, testBinding(), files)
			must(t, err)
			o := p.Offer
			if o.Version.Size != int64(size) || o.Version.SHA256 != sha256.Sum256(data) || p.Phase != Planned {
				t.Fatal("source version")
			}
			var want []byte
			for len(data) > 0 {
				n := min(BlockSize, len(data))
				sum := sha256.Sum256(data[:n])
				want = append(want, sum[:]...)
				data = data[n:]
			}
			if o.Manifest != sha256.Sum256(want) {
				t.Fatal("manifest hash")
			}
			st, err := receiverFor(b).Open(ctx, o.Binding, o, pagesFor(a, o))
			must(t, err)
			if st.Offer != o || st.Phase != Opened || st.Previous != nil {
				t.Fatal("open")
			}
			got, err := b.Page(ctx, o.Binding, o.ID, 0)
			if size == 0 && !errors.Is(err, ErrBinding) || size != 0 && (err != nil || !bytes.Equal(want, got)) {
				t.Fatalf("page: %v", err)
			}
			for _, i := range []int64{-1, o.Pages(), math.MaxInt64} {
				if _, err := a.Page(ctx, o.Binding, o.ID, i); !errors.Is(err, ErrBinding) {
					t.Fatal(i, err)
				}
			}
		})
	}
	for _, size := range []int64{-1, 0, 1, 1 << 32, 8<<30 + 1, 1 << 40, math.MaxInt64} {
		o := Offer{Version: version{Size: size}}
		if size > 0 {
			off, n, err := o.Block(o.Blocks() - 1)
			must(t, err)
			if off < 0 || n <= 0 || n > BlockSize || off+n != size {
				t.Fatal(size, off, n)
			}
			last, err := o.pageSize(o.Pages() - 1)
			must(t, err)
			if last <= 0 || last > pageBytes || int64(last)/32+(o.Pages()-1)*PageBlocks != o.Blocks() {
				t.Fatal(size, last)
			}
		}
		for _, i := range []int64{-1, o.Blocks(), math.MaxInt64} {
			if _, _, err := o.Block(i); !errors.Is(err, ErrBinding) {
				t.Fatal(size, i)
			}
		}
	}
}

// Real manifest and checksums, synthetic block digests. No TiB payload.
func TestSync2TiBManifest(t *testing.T) {
	_, b, files := stores(t)
	o := Offer{Binding: testBinding(), Files: files, ID: [16]byte{1}, Version: version{Size: 1<<40 + 1, Modified: time.Now().UTC(), SHA256: [32]byte{1}}}
	page := make([]byte, pageBytes)
	generate := func(_ context.Context, i int64) ([]byte, error) {
		n, _ := o.pageSize(i)
		for j := 0; j < n; j += 32 {
			binary.BigEndian.PutUint64(page[j:], uint64(i*PageBlocks+int64(j)/32))
		}
		return page[:n], nil
	}
	h := sha256.New()
	for i := int64(0); i < o.Pages(); i++ {
		p, _ := generate(t.Context(), i)
		h.Write(p)
	}
	o.Manifest = [32]byte(h.Sum(nil))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	b.Disk = &capacityDisk{free: 2 << 40, total: 3 << 40}
	_, err := receiverFor(b).Open(t.Context(), o.Binding, o, generate)
	must(t, err)
	got, err := b.Query(t.Context(), o.Binding, o.ID)
	must(t, err)
	runtime.ReadMemStats(&after)
	if got.Offer != o || o.Pages() != 1025 || o.Blocks() != 1048577 {
		t.Fatal("manifest shape")
	}
	for _, index := range []int64{1024, 1, 0, 1023} {
		want, _ := generate(t.Context(), index)
		got, err := b.Page(t.Context(), o.Binding, o.ID, index)
		must(t, err)
		if !bytes.Equal(want, got) {
			t.Fatal(index)
		}
	}
	actual, err := os.Stat(privateFile(t, b, 0, "pages"))
	must(t, err)
	if actual.Size() != (o.Blocks()+o.Pages())*32 {
		t.Fatal(actual.Size())
	}
	allocated := after.TotalAlloc - before.TotalAlloc
	t.Logf("simulated payload=%d blocks=%d pages=%d raw=%d disk=%d open+query Go allocations=%d", o.Version.Size, o.Blocks(), o.Pages(), 32*o.Blocks(), actual.Size(), allocated)
	if allocated >= 16<<20 {
		t.Fatal("manifest-sized allocation")
	}
}

// Opt-in. Requires at least 9 GiB free in TMPDIR. No network or payload copy.
func TestSync2RealLarge(t *testing.T) {
	if os.Getenv("OCTACT_SYNC2_LARGE") != "1" {
		t.Skip("opt in to write 8 GiB + 1 B")
	}
	a, b, files := stores(t)
	f, err := os.OpenFile(filepath.Join(a.Root, files.Source), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	must(t, err)
	h := sha256.New()
	start := time.Now()
	n, err := io.CopyN(io.MultiWriter(f, h), rand.NewChaCha8([32]byte{42}), 8<<30+1)
	must(t, err)
	must(t, f.Sync())
	must(t, f.Close())
	t.Logf("real source bytes=%d sha256=%x generation=%s", n, h.Sum(nil), time.Since(start))
	start = time.Now()
	p, err := a.Plan(t.Context(), testBinding(), files)
	must(t, err)
	o := p.Offer
	if o.Version.SHA256 != [32]byte(h.Sum(nil)) || o.Version.Size != n || o.Blocks() != 8193 || o.Pages() != 9 {
		t.Fatal("plan")
	}
	t.Logf("prehash=%s Plan including verification=%s blocks=%d pages=%d", p.Prehash, time.Since(start), o.Blocks(), o.Pages())
	restartOpen(t, a, b, o)
	last, err := b.Page(t.Context(), o.Binding, o.ID, 8)
	must(t, err)
	f, err = os.Open(filepath.Join(a.Root, files.Source))
	must(t, err)
	var tail [1]byte
	_, err = f.ReadAt(tail[:], 8<<30)
	must(t, err)
	must(t, f.Close())
	if len(last) != 32 || [32]byte(last) != sha256.Sum256(tail[:]) {
		t.Fatal("last digest")
	}
	must(t, os.Remove(filepath.Join(a.Root, files.Source)))
}
