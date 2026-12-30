package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"io"
	"os"
	"sync"

	"octact/core/ports"
)

// Tesseract is an optional target-side dependency. Never consult PATH,
// TESSDATA_PREFIX or caller-supplied paths, environment or config files.
func (platform) Recognize(ctx, _ context.Context, im *image.Gray, language string) (ports.OCRResult, ports.GUIError) {
	const exe = "/usr/bin/tesseract"
	out := ports.OCRResult{Engine: "tesseract", Language: "chi_sim+eng"}
	if language == "en-US" {
		out.Language = "eng"
	}
	if ctx.Err() != nil {
		return out, "ERR_CANCELLED"
	}
	input, writer, err := os.Pipe()
	if err != nil {
		return out, "ERR_IO"
	}
	defer input.Close()
	defer writer.Close()
	output, stdout, err := os.Pipe()
	if err != nil {
		return out, "ERR_IO"
	}
	defer output.Close()
	defer stdout.Close()
	diagnostics, stderr, err := os.Pipe()
	if err != nil {
		return out, "ERR_IO"
	}
	defer diagnostics.Close()
	defer stderr.Close()
	args := []string{exe, "stdin", "stdout", "-l", out.Language, "--psm", "6", "-c", "tessedit_create_tsv=1"}
	proc, err := os.StartProcess(exe, args, &os.ProcAttr{
		Dir: "/", Env: []string{"LC_ALL=C", "OMP_THREAD_LIMIT=1"}, Files: []*os.File{input, stdout, stderr},
	})
	if err != nil {
		if os.IsPermission(err) {
			return out, "ERR_OS_PERMISSION_REQUIRED"
		}
		return out, "ERR_UNAVAILABLE"
	}
	input.Close()
	stdout.Close()
	stderr.Close()
	stop := context.AfterFunc(ctx, func() { _ = proc.Kill() })
	defer stop()
	// Binary PGM is a fixed header plus the tightly packed Gray8 crop.
	header := fmt.Sprintf("P5\n%d %d\n255\n", im.Rect.Dx(), im.Rect.Dy())
	var wg sync.WaitGroup
	var writeErr, readErr, diagErr error
	data := cappedWriter{limit: 1 << 20}
	diag := cappedWriter{limit: 32 << 10}
	wg.Go(func() {
		defer writer.Close()
		if _, writeErr = io.WriteString(writer, header); writeErr == nil {
			_, writeErr = writer.Write(im.Pix)
		}
	})
	wg.Go(func() { _, readErr = io.Copy(&data, output) })
	wg.Go(func() { _, diagErr = io.Copy(&diag, diagnostics) })
	state, err := proc.Wait()
	wg.Wait()
	if ctx.Err() != nil {
		return out, "ERR_CANCELLED"
	}
	if data.truncated || diag.truncated {
		return out, "ERR_LIMIT"
	}
	// Tesseract can exit successfully after loading only one requested
	// language. Reject partial results. Never surface arbitrary stderr.
	detail := bytes.ToLower(diag.buf.Bytes())
	if bytes.Contains(detail, []byte("failed loading language")) || bytes.Contains(detail, []byte("error opening data file")) || bytes.Contains(detail, []byte("couldn't load any languages")) {
		return out, "ERR_OCR_LANGUAGE_MISSING"
	}
	if err != nil || !state.Success() || writeErr != nil || readErr != nil || diagErr != nil {
		return out, "ERR_IO"
	}
	words, code := parseTSV(data.buf.String(), im.Rect)
	out.Words = words
	return out, code
}
