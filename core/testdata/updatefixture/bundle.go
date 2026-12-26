// Package updatefixture builds portable test bundles with no node state.
package updatefixture

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const Manifest = "OCTACT-MANIFEST.sha256"

func Sample(exe, version string) map[string][]byte {
	out := map[string][]byte{}
	for _, name := range []string{exe, "LICENSE", "THIRD_PARTY_NOTICES.txt", "SBOM.json", "desktop/index.html", "desktop/octact-mark.svg", "desktop/assets/" + version + ".js", "desktop/assets/index.123.css"} {
		out[name] = []byte(version + " " + name)
	}
	Sign(out)
	return out
}
func Sign(f map[string][]byte) {
	delete(f, Manifest)
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(f)) {
		fmt.Fprintf(&b, "%x  %s\n", sha256.Sum256(f[name]), name)
	}
	f[Manifest] = []byte(b.String())
}

func Pack(t *testing.T, system string, f map[string][]byte, extra string, link bool) []byte {
	var buf bytes.Buffer
	var add func(string, []byte, bool)
	if system == "windows" {
		z := zip.NewWriter(&buf)
		add = func(name string, b []byte, isLink bool) {
			h := zip.FileHeader{Name: name}
			if isLink {
				h.SetMode(os.ModeSymlink | 0777)
			}
			w, e := z.CreateHeader(&h)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = w.Write(b); e != nil {
				t.Fatal(e)
			}
		}
		for n, b := range f {
			add(n, b, false)
		}
		if extra != "" {
			add(extra, []byte("x"), link)
		}
		if e := z.Close(); e != nil {
			t.Fatal(e)
		}
	} else {
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		add = func(name string, b []byte, isLink bool) {
			h := tar.Header{Name: name, Size: int64(len(b)), Mode: 0644}
			if name == "octact" {
				h.Mode = 0755
			}
			if isLink {
				h.Typeflag = tar.TypeLink
				h.Linkname = "LICENSE"
				h.Size = 0
				b = nil
			}
			if e := tw.WriteHeader(&h); e != nil {
				t.Fatal(e)
			}
			if len(b) > 0 {
				if _, e := tw.Write(b); e != nil {
					t.Fatal(e)
				}
			}
		}
		for n, b := range f {
			add(n, b, false)
		}
		if extra != "" {
			add(extra, []byte("x"), link)
		}
		if tw.Close() != nil || gz.Close() != nil {
			t.Fatal("close")
		}
	}
	return buf.Bytes()
}

// Build compiles the actual local entry point with the release linker contract.
func Build(t *testing.T, root, image, tag string) []byte {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-buildvcs=false", "-ldflags", "-X octact/core/app.Version="+tag+" -X octact/core/app.modified=false", "-o", image, "./platform/"+runtime.GOOS)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOPROXY=off", "GOTOOLCHAIN=local")
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("launcher: %v %s", e, out)
	}
	b, e := os.ReadFile(image)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
