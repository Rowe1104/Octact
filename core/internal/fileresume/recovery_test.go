package fileresume

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
)

func fixture(t *testing.T, size int) Request {
	t.Helper()
	r := request(directory(t))
	must(t, os.WriteFile(r.Source, bytes.Repeat([]byte("x"), size), 0600))
	must(t, os.WriteFile(r.Target, []byte("old"), 0600))
	must(t, r.Start(t.Context()))
	return r
}

func sidecar(r Request, name string) string {
	return filepath.Join(filepath.Dir(r.Target), fmt.Sprintf(".octact-resume-%x", r.ID), name)
}

func copyBytes(t *testing.T, r Request, limit, want int64) {
	t.Helper()
	n, err := r.Copy(t.Context(), limit)
	must(t, err)
	if n != want {
		t.Fatalf("copied %d, want %d", n, want)
	}
}

func TestBoundaries(t *testing.T) {
	for _, size := range []int{0, 1, blockSize - 1, blockSize, blockSize + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			r := request(directory(t))
			r.Replace = false
			raw := bytes.Repeat([]byte{0xf0}, size)
			must(t, os.WriteFile(r.Source, raw, 0600))
			must(t, r.Start(t.Context()))
			copyBytes(t, r, math.MaxInt64, int64(size))
			must(t, r.Commit(t.Context()))
			dest, err := os.ReadFile(r.Target)
			must(t, err)
			if !bytes.Equal(dest, raw) {
				t.Fatal("destination mismatch")
			}
		})
	}
}

func TestRepairAndRecheck(t *testing.T) {
	ctx := t.Context()
	r := fixture(t, 3*blockSize+1)
	copyBytes(t, r, 3, 3*blockSize)
	if !errors.Is(r.Commit(ctx), ErrState) {
		t.Fatal("committed incomplete file")
	}
	data := sidecar(r, "data")
	f, err := os.OpenFile(data, os.O_WRONLY, 0)
	must(t, err)
	// Corrupt the middle block. Simulate a write before checkpoint by
	// appending a correct tail byte. Neither may count as confirmed.
	_, err = f.WriteAt([]byte("z"), blockSize+2)
	must(t, err)
	_, err = f.WriteAt([]byte("x"), 3*blockSize)
	must(t, err)
	must(t, f.Close())
	s := checkStatus(t, r, Receiving)
	if s.FirstMissing != blockSize || s.MissingBytes != blockSize+1 {
		t.Fatalf("bad holes %+v", s)
	}
	copyBytes(t, r, 10, blockSize+1)
	copyBytes(t, r, 10, 0)
	must(t, os.Truncate(data, 2*blockSize+3))
	if !errors.Is(r.Commit(ctx), ErrIntegrity) {
		t.Fatal("committed truncated data")
	}
	checkFile(t, r.Target, "old")
	copyBytes(t, r, 10, blockSize+1)
	must(t, r.Commit(ctx))
	checkStatus(t, r, Committed)
}

func TestBindingAndCancel(t *testing.T) {
	ctx := t.Context()
	r := fixture(t, blockSize+1)
	must(t, r.run(ctx, false, func(*task) error {
		if err := r.Cancel(ctx); !errors.Is(err, ErrBusy) {
			t.Fatalf("cancelled active task: %v", err)
		}
		return nil
	}))
	copyBytes(t, r, 1, blockSize)
	for _, change := range []func(*Request){
		func(x *Request) { x.Peer[0]++ },
		func(x *Request) { x.Generation++ },
		func(x *Request) { x.Pull = !x.Pull },
		func(x *Request) { x.Replace = false },
		func(x *Request) { x.Source += "2" },
		func(x *Request) { x.Target += "2" },
	} {
		wrong := r
		change(&wrong)
		if _, err := wrong.Query(ctx); !errors.Is(err, ErrBinding) {
			t.Fatalf("wrong binding: %v", err)
		}
		if err := wrong.Cancel(ctx); !errors.Is(err, ErrBinding) {
			t.Fatalf("wrong cancellation: %v", err)
		}
	}
	paused, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.Copy(paused, 2); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if checkStatus(t, r, Receiving).MissingBytes != 1 {
		t.Fatal("lost progress")
	}
	must(t, r.Cancel(ctx))
	must(t, r.Cancel(ctx))
	checkStatus(t, r, Cancelled)
	if r.Start(ctx) == nil || !errors.Is(r.Commit(ctx), ErrState) {
		t.Fatal("reused cancelled ID")
	}
	for _, name := range []string{"pin", "data", "manifest", "previous"} {
		if _, err := os.Lstat(sidecar(r, name)); !os.IsNotExist(err) {
			t.Fatalf("%s remains", name)
		}
	}
	checkFile(t, r.Target, "old")
}

func TestRefuseUnsafeTarget(t *testing.T) {
	ctx := t.Context()
	r := request(directory(t))
	must(t, os.WriteFile(r.Source, []byte("new"), 0600))
	must(t, os.WriteFile(r.Target, []byte("old"), 0600))
	r.Replace = false
	if !errors.Is(r.Start(ctx), ErrTarget) {
		t.Fatal("replacement without consent")
	}
	r.Replace = true
	must(t, os.Chmod(r.Target, 0400))
	if !errors.Is(r.Start(ctx), ErrTarget) {
		t.Fatal("read-only target accepted")
	}
	checkFile(t, r.Target, "old")
	must(t, os.Chmod(r.Target, 0600))
	must(t, os.Remove(r.Target))
	must(t, r.Start(ctx))
	copyBytes(t, r, 1, 3)
	must(t, os.WriteFile(r.Target, []byte("other"), 0600))
	if !errors.Is(r.Commit(ctx), ErrTarget) {
		t.Fatal("replaced new file")
	}
	checkFile(t, r.Target, "other")
}

func TestRefuseSymlink(t *testing.T) {
	r := request(directory(t))
	must(t, os.WriteFile(r.Source, []byte("source"), 0600))
	if err := os.Symlink(r.Source, r.Target); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if !errors.Is(r.Start(t.Context()), ErrTarget) {
		t.Fatal("accepted symlink target")
	}
	checkFile(t, r.Source, "source")
}

func TestWholeFileCheck(t *testing.T) {
	r := fixture(t, 3)
	copyBytes(t, r, 1, 3)
	rewrite(t, sidecar(r, "data"), "bad")
	if !errors.Is(r.Commit(t.Context()), ErrIntegrity) {
		t.Fatal("committed same-length corrupted stage")
	}
	checkFile(t, r.Target, "old")
}

func rewrite(t *testing.T, path, contents string) {
	t.Helper()
	st, err := os.Stat(path)
	must(t, err)
	must(t, os.WriteFile(path, []byte(contents), 0600))
	must(t, os.Chtimes(path, st.ModTime(), st.ModTime()))
}

func TestSourceChange(t *testing.T) {
	for _, afterCopy := range []bool{false, true} {
		r := fixture(t, 3)
		if afterCopy {
			copyBytes(t, r, 1, 3)
		}
		rewrite(t, r.Source, "new")
		var err error
		if afterCopy {
			err = r.Commit(t.Context())
		} else {
			_, err = r.Copy(t.Context(), 1)
		}
		if !errors.Is(err, ErrSource) {
			t.Fatalf("accepted changed source: %v", err)
		}
		checkFile(t, r.Target, "old")
	}
}

func TestTargetConflict(t *testing.T) {
	ctx := t.Context()
	for _, replace := range []bool{false, true} {
		r := fixture(t, 4)
		copyBytes(t, r, 1, 4)
		if replace {
			st, err := os.Stat(r.Target)
			must(t, err)
			must(t, os.Remove(r.Target))
			must(t, os.WriteFile(r.Target, []byte("old"), 0600))
			must(t, os.Chtimes(r.Target, st.ModTime(), st.ModTime()))
		} else {
			rewrite(t, r.Target, "new")
		}
		if err := r.Commit(ctx); !errors.Is(err, ErrTarget) {
			t.Fatalf("missed conflict: %v", err)
		}
		if replace {
			checkFile(t, r.Target, "old")
		} else {
			checkFile(t, r.Target, "new")
		}
	}
}

func TestSourceTargetAliases(t *testing.T) {
	for _, kind := range []string{"hard-link", "case", "linked-after-copy"} {
		t.Run(kind, func(t *testing.T) {
			r := request(directory(t))
			r.Source = filepath.Join(filepath.Dir(r.Target), "source")
			must(t, os.WriteFile(r.Source, []byte("original"), 0600))
			switch kind {
			case "hard-link":
				must(t, os.Link(r.Source, r.Target))
			case "case":
				r.Target = filepath.Join(filepath.Dir(r.Source), "SOURCE")
				if _, err := os.Stat(r.Target); os.IsNotExist(err) {
					t.Skip("case-sensitive filesystem")
				} else {
					must(t, err)
				}
			case "linked-after-copy":
				// Match both versions so only the identity check can detect
				// a different source name now referring to the target itself.
				st, err := os.Stat(r.Source)
				must(t, err)
				must(t, os.WriteFile(r.Target, []byte("original"), 0600))
				must(t, os.Chtimes(r.Target, st.ModTime(), st.ModTime()))
				must(t, r.Start(t.Context()))
				copyBytes(t, r, 1, st.Size())
				must(t, os.Remove(r.Source))
				must(t, os.Link(r.Target, r.Source))
			}
			var err error
			if kind == "linked-after-copy" {
				err = r.Commit(t.Context())
			} else {
				err = r.Start(t.Context())
			}
			if !errors.Is(err, ErrTarget) {
				t.Fatalf("accepted aliased target: %v", err)
			}
			src, err := os.Stat(r.Source)
			must(t, err)
			dst, err := os.Stat(r.Target)
			must(t, err)
			if !os.SameFile(src, dst) {
				t.Fatal("source and target no longer refer to the same file")
			}
			checkFile(t, r.Target, "original")
		})
	}
}

func TestPrivateTarget(t *testing.T) {
	r := fixture(t, 3)
	copyBytes(t, r, 1, 3)
	other := r
	other.ID[0]++
	other.Source = r.Target
	other.Target = sidecar(r, "data")
	if err := other.Start(t.Context()); !errors.Is(err, ErrBinding) {
		t.Fatalf("accepted private file as target: %v", err)
	}
	checkFile(t, other.Target, "xxx")
	checkFile(t, r.Target, "old")
	must(t, r.Commit(t.Context()))
	checkFile(t, r.Target, "xxx")
}

func TestCorruptState(t *testing.T) {
	for _, name := range []string{"manifest", "state", "data"} {
		t.Run(name, func(t *testing.T) {
			r := fixture(t, 3)
			path := sidecar(r, name)
			must(t, os.Remove(path))
			if name == "data" {
				// A foreign file linked in place of the stage must never be written.
				must(t, os.Link(r.Target, path))
			} else {
				must(t, os.WriteFile(path, []byte("bad"), 0600))
			}
			if _, err := r.Copy(t.Context(), 1); !errors.Is(err, ErrIntegrity) {
				t.Fatal(err)
			}
			checkFile(t, r.Target, "old")
		})
	}
}

func TestInterruptedCommit(t *testing.T) {
	for _, point := range []string{"intent", "published", "same-content-other-file", "changed-after-rename"} {
		t.Run(point, func(t *testing.T) {
			ctx := t.Context()
			r := fixture(t, 3)
			copyBytes(t, r, 1, 3)
			// Close all handles at the exact production boundaries, before receipt.
			must(t, r.run(ctx, false, func(task *task) error {
				if err := task.prepare(ctx); err != nil {
					return err
				}
				if point == "intent" {
					return nil
				}
				return task.install()
			}))
			if point == "same-content-other-file" {
				must(t, os.Remove(r.Target))
				must(t, os.WriteFile(r.Target, []byte("xxx"), 0600))
			}
			if point == "changed-after-rename" {
				rewrite(t, r.Target, "new")
			}
			if point == "published" {
				checkStatus(t, r, Committed)
				rewrite(t, r.Target, "new")
				checkStatus(t, r, Committed) // historical receipt
			} else if _, err := r.Query(ctx); !errors.Is(err, ErrUnknown) {
				t.Fatalf("ambiguous outcome: %v", err)
			}
			if !errors.Is(r.Commit(ctx), ErrState) || !errors.Is(r.Cancel(ctx), ErrState) {
				t.Fatal("replayed or discarded intent")
			}
			want := map[string]string{"intent": "old", "published": "new", "same-content-other-file": "xxx", "changed-after-rename": "new"}
			checkFile(t, r.Target, want[point])
		})
	}
}

func TestCompetingCommits(t *testing.T) {
	ctx := t.Context()
	a := fixture(t, 3)
	b := a
	b.ID[0]++
	must(t, b.Start(ctx))
	copyBytes(t, a, 1, 3)
	copyBytes(t, b, 1, 3)
	var wg sync.WaitGroup
	var first, second error
	wg.Go(func() { first = a.Commit(ctx) })
	wg.Go(func() { second = b.Commit(ctx) })
	wg.Wait()
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, ErrTarget) {
		t.Fatalf("commits: %v, %v", first, second)
	}
	checkFile(t, a.Target, "xxx")
}

func TestPublicationIsolation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		published := fixture(t, 3)
		copyBytes(t, published, 1, 3)
		must(t, published.run(ctx, false, func(task *task) error {
			if err := task.prepare(ctx); err != nil {
				return err
			}
			return task.install() // pending recovery
		}))

		ready := func(id byte, target string) Request {
			r := published
			r.ID[0], r.Target = id, target
			must(t, r.Start(ctx))
			copyBytes(t, r, 1, 3)
			return r
		}
		owner := ready(2, published.Target)
		same := ready(3, owner.Target)
		must(t, os.Link(owner.Target, owner.Target+".alias"))
		alias := ready(4, owner.Target+".alias")
		other := ready(5, owner.Target+".other")

		// Hold a publication at a known boundary. Wait for each contender
		// to block on the actual gate, without sleeps or filesystem timing.
		must(t, owner.run(ctx, false, func(task *task) error {
			return task.withTarget(ctx, func(ctx context.Context) error {
				must(t, other.Commit(ctx))
				checkStatus(t, other, Committed)
				for _, op := range []func(context.Context) error{
					same.Commit, alias.Commit,
					func(c context.Context) error { _, err := published.Query(c); return err },
				} {
					wait, cancel := context.WithCancel(ctx)
					result := make(chan error, 1)
					go func() { result <- op(wait) }()
					synctest.Wait()
					select {
					case err := <-result:
						cancel()
						t.Fatalf("contender did not wait: %v", err)
					default:
					}
					cancel()
					if err := <-result; !errors.Is(err, context.Canceled) {
						t.Fatalf("waiting task: %v", err)
					}
				}
				return nil
			})
		}))
		checkStatus(t, published, Committed)
		checkStatus(t, same, Receiving)
		must(t, same.Commit(ctx))
		if err := owner.Commit(ctx); !errors.Is(err, ErrTarget) {
			t.Fatalf("missed intervening publication: %v", err)
		}
	})
}
