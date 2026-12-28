package node

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestTransferInterruptedKeepsDestination(t *testing.T) {
	for _, tree := range []bool{false, true} {
		src := t.TempDir()
		if tree {
			if err := os.WriteFile(filepath.Join(src, "first"), []byte("first"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		path := filepath.Join(src, "中文 & file")
		if err := os.WriteFile(path, bytes.Repeat([]byte("abc"), 4096), 0600); err != nil {
			t.Fatal(err)
		}
		if !tree {
			src = path
		}
		var data bytes.Buffer
		if _, err := writeTarSource(src, &data); err != nil {
			t.Fatal(err)
		}
		for _, cut := range []int{data.Len() / 2, data.Len() - 1536, data.Len() - 1024, data.Len() - 1} {
			for _, old := range []bool{false, true} {
				dir := t.TempDir()
				dst := filepath.Join(dir, filepath.Base(path))
				if old {
					if err := os.WriteFile(dst, []byte("old"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				target := dst
				if tree {
					target = dir
				}
				_, err := extractTarDest(target, tree, bytes.NewReader(data.Bytes()[:cut]))
				got, readErr := os.ReadFile(dst)
				entries, _ := os.ReadDir(dir)
				if err == nil || old && (string(got) != "old" || len(entries) != 1) || !old && (!os.IsNotExist(readErr) || len(entries) != 0) {
					t.Errorf("tree=%v old=%v cut=%d err=%v visible=%d bytes entries=%d", tree, old, cut, err, len(got), len(entries))
				}
			}
		}
	}
}

func TestTransferIntegrityAndCancel(t *testing.T) {
	src := filepath.Join(t.TempDir(), "file")
	body := []byte("验收 & 286")
	if err := os.WriteFile(src, body, 0600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := writeTarSource(src, &buf); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(dst, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"digest", "tail", "cancel", "deadline", "readonly", "extra"} {
		raw := bytes.Clone(buf.Bytes())
		ctx, cancel := context.WithCancel(t.Context())
		switch bad {
		case "digest":
			raw[bytes.Index(raw, body)] ^= 1
		case "tail":
			raw[len(raw)-1] = 1
		case "extra":
			raw = append(raw, 1)
		case "readonly":
			if err := os.Chmod(dst, 0400); err != nil {
				t.Fatal(err)
			}
		case "cancel":
			cancel()
		case "deadline":
			cancel()
			ctx, cancel = context.WithTimeout(t.Context(), -1)
		}
		_, err := receiveTar(ctx, dst, false, bytes.NewReader(raw))
		cancel()
		if err == nil {
			t.Fatalf("%s accepted", bad)
		}
		if bad == "readonly" {
			if err := os.Chmod(dst, 0600); err != nil {
				t.Fatal(err)
			}
		}
		b, err := os.ReadFile(dst)
		items, _ := os.ReadDir(filepath.Dir(dst))
		if err != nil || string(b) != "old" || len(items) != 1 {
			t.Fatalf("%s: %q %v %v", bad, b, err, items)
		}
	}
	if _, err := extractTarDest(dst, false, bytes.NewReader(buf.Bytes())); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(dst)
	if !bytes.Equal(body, b) {
		t.Fatal("replacement failed")
	}
}

func TestTransferRollback(t *testing.T) {
	for _, mode := range []int64{0600, 0400} {
		t.Run(strconv.FormatInt(mode, 8), func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "old"), []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			r, err := os.OpenRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			b := transferBatch{root: r}

			for _, name := range []string{"old", "new", "last"} {
				if err := b.stage(t.Context(), name, &tar.Header{Size: 3, Mode: mode}, strings.NewReader("new")); err != nil {
					t.Fatal(err)
				}
			}
			// Force the last rename to fail after two successful replacements.
			b.files[2].name = filepath.Join("absent", "last")
			err = b.publish(t.Context())
			if e := b.cleanup(); e != nil {
				t.Fatal(e)
			}
			if err == nil {
				t.Fatal("unexpected success")
			}
			items, _ := os.ReadDir(root)
			v, _ := os.ReadFile(filepath.Join(root, "old"))
			if string(v) != "old" || len(items) != 1 {
				t.Fatalf("rollback: %q %v", v, items)
			}
		})
	}
}

func TestTransferConcurrentCommit(t *testing.T) {
	dir := t.TempDir()
	const count = 8
	ready := make(chan string, count)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() {
			b := strings.Repeat(strconv.Itoa(i), 65536)
			src := filepath.Join(t.TempDir(), "source")
			if err := os.WriteFile(src, []byte(b), 0600); err != nil {
				t.Error(err)
				return
			}
			var buf bytes.Buffer
			if _, err := writeTarSource(src, &buf); err != nil {
				t.Error(err)
				return
			}
			<-start
			if _, err := extractTarDest(filepath.Join(dir, "dest"), false, &buf); err != nil {
				t.Error(err)
				return
			}
			ready <- b
		})
	}
	close(start)
	wg.Wait()
	close(ready)
	data, err := os.ReadFile(filepath.Join(dir, "dest"))
	items, _ := os.ReadDir(dir)
	if err != nil || len(items) != 1 {
		t.Fatalf("residue: %v %v", items, err)
	}
	for v := range ready {
		if v == string(data) {
			return
		}
	}
	t.Fatal("mixed file")
}

func TestTransferRefusesLink(t *testing.T) {
	d := t.TempDir()
	src := filepath.Join(d, "source")
	link := filepath.Join(d, "link")
	if err := os.WriteFile(src, []byte("src"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(src, link); err != nil {
		t.Skip(err)
	}
	var b bytes.Buffer
	if _, err := writeTarSource(src, &b); err != nil {
		t.Fatal(err)
	}
	if _, err := extractTarDest(link, false, &b); err == nil {
		t.Fatal("accepted symlink")
	}
}

func extractTarDest(dst string, tree bool, r io.Reader) (transferStats, error) {
	return receiveTar(context.Background(), dst, tree, r)
}

func TestTransferVisibility(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "old")
	if err := os.WriteFile(dst, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	defer pw.Close()
	go func() {
		defer pr.Close()
		_, err := receiveTar(ctx, dst, false, pr)
		done <- err
	}()
	tw := tar.NewWriter(pw)
	if err := tw.WriteHeader(&tar.Header{Name: "file", Size: 3, Mode: 0600}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("new")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Flush(); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(dst); err != nil || string(raw) != "old" {
		t.Fatalf("published before marker: %q %v", raw, err)
	}
	cancel()
	pw.CloseWithError(context.Canceled)
	if <-done == nil {
		t.Fatal("cancelled transfer succeeded")
	}
	raw, err := os.ReadFile(dst)
	files, _ := os.ReadDir(dir)
	if err != nil || string(raw) != "old" || len(files) != 1 {
		t.Fatalf("partial write: %q %v %v", raw, err, files)
	}
}
