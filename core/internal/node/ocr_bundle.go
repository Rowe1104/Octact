package node

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"slices"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

// Only desktop packages bind a digest. No environment variable, request or
// sidecar manifest can grant an unbundled binary permission to start a helper.
var ocrBundleHash string

func (e *Engine) recognizeFrame(ctx context.Context, req protocol.GUIOCR, gray *image.Gray) (ports.OCRResult, string, error) {
	var none ports.OCRResult
	system, _ := e.native.Target()
	basic, ok := e.native.(ports.OCRHost)
	mode, reason := selectOCR(req.Mode, system, ocrBundleHash != "", ok)
	if mode == "basic" {
		if !ok {
			return none, "", protocol.ErrUnavailable
		}
		out, code := basic.Recognize(ctx, e.ctx, gray, req.Language)
		if code == "" {
			return out, reason, nil
		}
		// Windows reports capability at engine creation, before submitting
		// any frame. Never retry empty output, timeout or a failed inference.
		if req.Mode != "auto" || ocrBundleHash == "" || !out.BasicUnavailable || (code != "ERR_UNAVAILABLE" && code != "ERR_OCR_LANGUAGE_MISSING") {
			return none, "", code
		}
		reason = "basic_unavailable"
	}
	host, ok := e.native.(ports.OCRHelperHost)
	if !ok || len(ocrBundleHash) != 64 {
		return none, "", protocol.ErrUnavailable
	}
	exe, err := os.Executable()
	if err != nil || !filepath.IsAbs(exe) {
		return none, "", protocol.ErrUnavailable
	}
	root := filepath.Dir(exe)
	if system == "windows" {
		root = filepath.Join(root, "resources")
		if !ocrDirectory(root) {
			return none, "", protocol.ErrUnavailable
		}
	}
	dir := filepath.Join(root, "ocr")
	if err := verifyOCRBundle(ctx, dir, system, ocrBundleHash); err != nil {
		e.ocrHelper.mu.Lock()
		e.ocrHelper.stopLocked()
		e.ocrHelper.mu.Unlock()
		return none, "", err
	}
	out, err := e.ocrHelper.run(ctx, e.ctx, host, dir, gray)
	return out, reason, err
}

func selectOCR(mode, system string, bundled, basic bool) (string, string) {
	if mode != "auto" {
		return mode, "explicit"
	}
	// A Linux desktop always has its bundled engine. Avoid probing an
	// external Tesseract process or relying on distro language data in auto.
	if bundled && (system == "linux" || !basic) {
		return "enhanced", "bundled_default"
	}
	return "basic", "basic_available"
}

func ocrDirectory(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0
}

// Same canonical SHA256SUMS stream as packaging/release/ocr.py. Verify every
// entry and reject extra files, including unexpected loadable libraries.
func verifyOCRBundle(ctx context.Context, dir, system, digest string) error {
	helper, lib := "octact-ocr-helper", "libonnxruntime.so.1"
	if system == "windows" {
		helper, lib = helper+".exe", "onnxruntime.dll"
	}
	names := []string{helper, lib, "models/det.onnx", "models/rec.onnx", "models/keys.txt", "licenses/Apache-2.0.txt", "licenses/ORT.txt", "licenses/ThirdPartyNotices.txt", "licenses/NOTICE.txt"}
	slices.Sort(names)
	seen := 0
	for _, sub := range []string{"", "models", "licenses"} {
		path := filepath.Join(dir, sub)
		if !ocrDirectory(path) {
			return protocol.ErrUnavailable
		}
		f, err := os.Open(path)
		if err != nil {
			return protocol.ErrUnavailable
		}
		entries, err := f.ReadDir(len(names) + 3)
		f.Close()
		if err != nil && err != io.EOF {
			return protocol.ErrUnavailable
		}
		for _, entry := range entries {
			name := entry.Name()
			if sub == "" && (name == "models" || name == "licenses") {
				continue
			}
			if sub != "" {
				name = sub + "/" + name
			}
			if !slices.Contains(names, name) {
				return protocol.ErrUnavailable
			}
			seen++
		}
	}
	if seen != len(names) {
		return protocol.ErrUnavailable
	}
	total := sha256.New()
	buf := make([]byte, 512<<10)
	budget := int64(96 << 20)
	for _, name := range names {
		if ctx.Err() != nil {
			return waitError(ctx)
		}
		path := filepath.Join(dir, name)
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > budget || system == "linux" && name == helper && st.Mode().Perm()&0111 == 0 {
			return protocol.ErrUnavailable
		}
		budget -= st.Size()
		f, err := os.Open(path)
		if err != nil {
			return protocol.ErrUnavailable
		}
		opened, err := f.Stat()
		if err != nil || !os.SameFile(st, opened) {
			f.Close()
			return protocol.ErrUnavailable
		}
		hash := sha256.New()
		n, err := io.CopyBuffer(hash, io.LimitReader(ocrInput{ctx, f}, st.Size()+1), buf)
		f.Close()
		if ctx.Err() != nil {
			return waitError(ctx)
		}
		if err != nil || n != st.Size() {
			return protocol.ErrUnavailable
		}
		fmt.Fprintf(total, "%x  %s\n", hash.Sum(nil), name)
	}
	if hex.EncodeToString(total.Sum(nil)) != digest {
		return protocol.ErrUnavailable
	}
	return nil
}

type ocrInput struct {
	context.Context
	io.Reader
}

func (r ocrInput) Read(p []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
