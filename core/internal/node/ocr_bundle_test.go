package node

import (
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

func TestOCRBundleIntegrity(t *testing.T) {
	dir := t.TempDir()
	digest := sha256.New()
	for _, name := range []string{"licenses/Apache-2.0.txt", "licenses/NOTICE.txt", "licenses/ORT.txt", "licenses/ThirdPartyNotices.txt", "models/det.onnx", "models/keys.txt", "models/rec.onnx", "octact-ocr-helper.exe", "onnxruntime.dll"} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("input"), 0600); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(digest, "%x  %s\n", sha256.Sum256([]byte("input")), name)
	}
	check := func(ctx context.Context, want error) {
		t.Helper()
		if err := verifyOCRBundle(ctx, dir, "windows", fmt.Sprintf("%x", digest.Sum(nil))); err != want {
			t.Fatal(err)
		}
	}
	check(t.Context(), nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	check(ctx, protocol.ErrCancelled)
	extra := filepath.Join(dir, "unexpected.dll")
	if err := os.WriteFile(extra, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	check(t.Context(), protocol.ErrUnavailable)
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "models", "det.onnx")
	if err := os.WriteFile(p, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	check(t.Context(), protocol.ErrUnavailable)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	check(t.Context(), protocol.ErrUnavailable)
}

func TestOCRModes(t *testing.T) {
	for _, tc := range []struct {
		request, system string
		bundled, basic  bool
		actual, reason  string
	}{
		{"auto", "linux", true, true, "enhanced", "bundled_default"},
		{"auto", "windows", true, false, "enhanced", "bundled_default"},
		{"auto", "windows", true, true, "basic", "basic_available"},
		{"auto", "windows", false, true, "basic", "basic_available"},
		{"enhanced", "windows", false, true, "enhanced", "explicit"},
		{"basic", "linux", true, false, "basic", "explicit"},
	} {
		mode, reason := selectOCR(tc.request, tc.system, tc.bundled, tc.basic)
		if mode != tc.actual || reason != tc.reason {
			t.Fatal(tc, mode, reason)
		}
	}
	_, h := sampleOCR()
	calls := 0
	h.recognize = func(*image.Gray, string) (ports.OCRResult, ports.GUIError) {
		calls++
		return ports.OCRResult{Engine: "test"}, ""
	}
	e := New(h, t.TempDir(), "test")
	e.ctx = t.Context()
	for _, mode := range []string{"", `,"mode":"auto"`, `,"mode":"basic"`} {
		v, err := e.handleGUIOCR(t.Context(), []byte(`{"window":"42","pid":810`+mode+"}"))
		if err != nil {
			t.Fatal(err)
		}
		out := v.(result)
		if out["mode"] != "basic" || out["words"] == nil || out["segments"] != nil || out["selection_reason"] == nil {
			t.Fatal("wrong mode")
		}
	}
	if calls != 3 {
		t.Fatal("empty results retried")
	}
	if _, err := e.handleGUIOCR(t.Context(), []byte(`{"window":"42","pid":810,"mode":"enhanced"}`)); err != protocol.ErrUnavailable || calls != 3 {
		t.Fatal("unexpected basic fallback", err)
	}
}
