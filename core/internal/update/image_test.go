package update

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"octact/core/testdata/updatefixture"
)

// This builds the real launcher with the same linker contract as a release.
// The version probe must be offline even with no provisioned identity.
func TestReleaseImageIdentity(t *testing.T) {
	const tag = "v0.12.3"
	dir := filepath.Join(t.TempDir(), "便携 版 #1")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(dir, program(runtime.GOOS))
	b := updatefixture.Build(t, filepath.Join("..", "..", ".."), image, tag)
	if !target(b, runtime.GOOS, runtime.GOARCH) || target(b, "other", runtime.GOARCH) || target(b, runtime.GOOS, "other") || target(b[:64], runtime.GOOS, runtime.GOARCH) {
		t.Fatal("platform validation")
	}
	if !probe(t.Context(), image, tag, runtime.GOOS, runtime.GOARCH) || probe(t.Context(), image, "v0.12.4", runtime.GOOS, runtime.GOARCH) {
		t.Fatal("version validation")
	}
}
