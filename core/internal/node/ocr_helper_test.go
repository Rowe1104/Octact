package node

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

type testLauncher func(string) (*ports.OCRPipe, error)

func (f testLauncher) StartOCRHelper(dir string) (*ports.OCRPipe, error) { return f(dir) }

func numbers(v ...uint32) []byte {
	var b bytes.Buffer
	if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func TestOCRSegmentTransport(t *testing.T) {
	var input, output bytes.Buffer
	input.Write(numbers(0x3152434f, 0, 2))
	for _, s := range []string{"确认 Apply", "确认 Apply"} {
		input.Write(numbers(2, 3, 40, 13, 875000, uint32(len(s))))
		input.WriteString(s)
	}
	pipe := &ports.OCRPipe{Reader: &input, Writer: &output}
	gray := image.NewGray(image.Rect(0, 0, 50, 20))
	segments, err := exchangeOCR(pipe, gray, true)
	if err != nil || len(segments) != 2 || segments[0].Text != "确认 Apply" || *segments[1].Confidence != 87.5 || !bytes.Equal(output.Bytes(), append(numbers(50, 20), gray.Pix...)) {
		t.Fatal("bad helper exchange", err)
	}
	d, _ := sampleOCR()
	payload, err := ocrPayload(d.w, ports.Rect{X: 5, Y: 20, Width: 100, Height: 40}, 50, 20, ports.OCRResult{Segments: segments})
	if err != nil || payload["words"] != nil || payload["granularity"] != "segment" || payload["text"] != "确认 Apply\n确认 Apply" || payload["confidence_kind"] != "ctc_mean_0_100" || payload["mode"] != "enhanced" {
		t.Fatal("bad segment metadata")
	}
	items := payload["segments"].([]result)
	if len(items) != 2 || items[0]["point"] != (ports.Point{X: .22, Y: .19}) {
		t.Fatal("split a segment or changed geometry")
	}
}

func TestOCRBadHelperFrames(t *testing.T) {
	for _, tc := range []struct {
		input []byte
		code  string
	}{
		{nil, "ERR_UNAVAILABLE"},
		{numbers(1), "ERR_UNAVAILABLE"},
		{numbers(2), "ERR_LIMIT"},
		{numbers(3), "ERR_OCR_LANGUAGE_MISSING"},
		{numbers(55), "ERR_PARSE"},
		{numbers(0x3152434f), "ERR_IO"},
		{numbers(0x3152434f, 4), "ERR_IO"},
		{numbers(0x3152434f, 0, 513), "ERR_LIMIT"},
		{numbers(0x3152434f, 0, 1, 0, 0, 1, 1, 800000, 65537), "ERR_LIMIT"},
		{numbers(0x3152434f, 0, 1, 0, 0, 1, 1, 1000001, 1), "ERR_PARSE"},
		{numbers(0x3152434f, 0, 1, 1, 0, 2, 1, 700000, 1), "ERR_PARSE"},
		{numbers(0x3152434f, 0, 1, 0, 0, 1, 1, 700000, 1), "ERR_IO"},
		{append(numbers(0x3152434f, 0, 1, 0, 0, 1, 1, 700000, 1), 0xff), "ERR_ENCODING"},
	} {
		var sent bytes.Buffer
		_, err := exchangeOCR(&ports.OCRPipe{Reader: bytes.NewReader(tc.input), Writer: &sent}, image.NewGray(image.Rect(0, 0, 2, 2)), true)
		if err == nil || err.Error() != tc.code || !bytes.HasPrefix(tc.input, []byte("OCR1")) && sent.Len() > 0 {
			t.Fatal(tc.code, err, sent.Len())
		}
	}
}

func TestOCRHelperLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := new(Engine)
		var starts int32
		var stops atomic.Int32
		h := testLauncher(func(dir string) (*ports.OCRPipe, error) {
			starts++
			return &ports.OCRPipe{Reader: bytes.NewReader(numbers(0x3152434f, 0, 0, 0, 0)), Writer: io.Discard, Stop: sync.OnceFunc(func() { stops.Add(1) })}, nil
		})
		call := func(dir string) error {
			out, err := e.ocrHelper.run(t.Context(), t.Context(), h, dir, image.NewGray(image.Rect(0, 0, 4, 3)))
			if err == nil && (out.Segments == nil || out.Words != nil) {
				t.Fatal("empty frame contract")
			}
			return err
		}
		if call("dir") != nil {
			t.Fatal("first")
		}
		time.Sleep(20 * time.Second)
		if call("dir") != nil || starts != 1 {
			t.Fatal("reuse")
		}
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if stops.Load() != 0 {
			t.Fatal("stale timer")
		}
		time.Sleep(11 * time.Second)
		synctest.Wait()
		if stops.Load() != 1 {
			t.Fatal("idle leak")
		}
		if call("dir") != nil || call("second") != nil || call("new") != nil || starts != 4 || stops.Load() != 3 {
			t.Fatal("directory change")
		}
		e.ocrHelper.mu.Lock()
		e.ocrHelper.stopLocked()
		e.ocrHelper.mu.Unlock()
		if stops.Load() != 4 {
			t.Fatal("stop")
		}
		if call("new") != nil {
			t.Fatal("restart")
		}
		e.ocrHelper.shutdown()
		if stops.Load() != starts || call("new") != protocol.ErrCancelled {
			t.Fatal("shutdown leak")
		}
	})
}

func TestOCRHelperInterruption(t *testing.T) {
	for _, reason := range []string{"cancel", "shutdown", "crash", "missing"} {
		t.Run(reason, func(t *testing.T) {
			e := new(Engine)
			ready := make(chan bool)
			var stops atomic.Int32
			r, w := io.Pipe()
			defer r.Close()
			defer w.Close()
			h := testLauncher(func(string) (*ports.OCRPipe, error) {
				if reason == "missing" {
					return nil, errors.New("private diagnostic")
				}
				close(ready)
				return &ports.OCRPipe{Reader: r, Writer: io.Discard, Stop: sync.OnceFunc(func() { stops.Add(1); r.Close() })}, nil
			})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			lifetime, stop := context.WithCancel(t.Context())
			defer stop()
			result := make(chan error, 1)
			go func() {
				_, err := e.ocrHelper.run(ctx, lifetime, h, "trusted", image.NewGray(image.Rect(0, 0, 1, 1)))
				result <- err
			}()
			if reason == "missing" {
				if <-result != protocol.ErrUnavailable {
					t.Fatal("launch failure")
				}
				return
			}
			<-ready
			if e.ocrHelper.mu.TryLock() {
				t.Fatal("running helper not protected")
			}
			want := protocol.ErrCancelled
			switch reason {
			case "cancel":
				cancel()
			case "shutdown":
				stop()
			case "crash":
				w.Close()
				want = protocol.ErrUnavailable
			}
			select {
			case err := <-result:
				if err != want || stops.Load() != 1 {
					t.Fatal(err, stops.Load())
				}
			case <-time.After(3 * time.Second):
				t.Fatal("blocked IO")
			}
		})
	}
}

func TestOCRInferenceFailureDiscardsSession(t *testing.T) {
	var r ocrRuntime
	defer r.shutdown()
	var starts, stops int
	launcher := testLauncher(func(string) (*ports.OCRPipe, error) {
		starts++
		replies := numbers(0x3152434f, 0, 0, 4)
		return &ports.OCRPipe{Reader: bytes.NewReader(replies), Writer: io.Discard, Stop: sync.OnceFunc(func() { stops++ })}, nil
	})
	run := func() error {
		_, err := r.run(t.Context(), t.Context(), launcher, "verified", image.NewGray(image.Rect(0, 0, 2, 2)))
		return err
	}
	if run() != nil || run() != protocol.ErrIO || starts != 1 || stops != 1 {
		t.Fatal("failed session not discarded")
	}
	if run() != nil || starts != 2 {
		t.Fatal("fresh request did not restart")
	}
}
