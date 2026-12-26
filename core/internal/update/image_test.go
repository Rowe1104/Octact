package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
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
	cmd := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-buildvcs=false", "-ldflags", "-X octact/core/app.Version="+tag+" -X octact/core/app.modified=false", "-o", image, "./platform/"+runtime.GOOS)
	cmd.Dir = filepath.Join("..", "..", "..")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOPROXY=off", "GOTOOLCHAIN=local")
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("launcher: %v %s", e, out)
	}
	b, e := os.ReadFile(image)
	if e != nil {
		t.Fatal(e)
	}
	if !target(b, runtime.GOOS, runtime.GOARCH) || target(b, "other", runtime.GOARCH) || target(b, runtime.GOOS, "other") || target(b[:64], runtime.GOOS, runtime.GOARCH) {
		t.Fatal("platform validation")
	}
	if !probe(t.Context(), image, tag, runtime.GOOS, runtime.GOARCH) || probe(t.Context(), image, "v0.12.4", runtime.GOOS, runtime.GOARCH) {
		t.Fatal("version validation")
	}
}
