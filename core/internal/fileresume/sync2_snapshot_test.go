//go:build octact_native

package fileresume

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"octact/platform/syncdisk"
)

// Stop a shared reader after it opens the snapshot but before it measures
// the link count. The independent writer uses the normal task lock.
type snapshotReader struct {
	syncdisk.Disk
	advance func()
}

func (d snapshotReader) Links(f *os.File) (uint64, error) {
	if filepath.Base(f.Name()) == "progress" {
		d.advance()
	}
	return d.Disk.Links(f)
}

func TestSync2SnapshotReplacement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows can deny rename while the old snapshot is open")
	}
	for _, op := range []string{"query", "open", "page", "usage", "busy", "corrupt", "extra link"} {
		t.Run(op, func(t *testing.T) {
			ctx := t.Context()
			a, r, o := opened(t, 9, false)
			path := privateFile(t, r.PlanStore, 0, "progress")
			reader := r.PlanStore
			writes := 0
			reader.Disk = snapshotReader{advance: func() {
				if writes > 0 && op != "busy" {
					return
				}
				writes++
				if op == "usage" {
					// A writer already holding the task lock can publish a
					// checkpoint while another process rebuilds accounting.
					must(t, r.run(ctx, o.Binding, o, func(task *receiveTask) error {
						return task.persist(ctx)
					}))
				} else if writes == 1 {
					must(t, r.Transfer(ctx, o.Binding, o, a, nil))
				} else {
					must(t, r.Prepare(ctx, o.Binding, o, a))
				}
				switch op {
				case "corrupt":
					must(t, os.Truncate(path, 1))
				case "extra link":
					must(t, os.Link(path, path+".alias"))
				}
			}}
			var err error
			switch op {
			case "open":
				x := o
				x.ID[0] ^= 1
				x.Target = "另一目标 + Ω"
				_, err = receiverFor(reader).Open(ctx, x.Binding, x, pagesFor(a, o))
			case "usage":
				_, err = receiverFor(reader).Usage(ctx)
			case "page":
				_, err = reader.Page(ctx, o.Binding, o.ID, 0)
			default:
				_, err = reader.Query(ctx, o.Binding, o.ID)
			}
			if writes == 0 {
				t.Fatal("reader missed replacement")
			}
			switch op {
			case "busy":
				if !errors.Is(err, ErrBusy) || writes != 3 {
					t.Fatalf("replacement attempts=%d, error=%v", writes, err)
				}
			case "corrupt", "extra link":
				if !errors.Is(err, ErrIntegrity) {
					t.Fatalf("accepted invalid replacement: %v", err)
				}
			default:
				must(t, err)
			}
		})
	}
}
