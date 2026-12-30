package node

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/mcp"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

type ocrDesktop struct {
	testDesktop
	w          ports.Window
	captureErr ports.GUIError
	captures   atomic.Int32
}

func (d *ocrDesktop) Windows(context.Context, string) ([]ports.Window, ports.GUIError) {
	return []ports.Window{d.w}, ""
}
func (d *ocrDesktop) Capture(_ context.Context, w ports.Window) (image.Image, ports.GUIError) {
	d.captures.Add(1)
	if d.captureErr != "" {
		return nil, d.captureErr
	}
	im := image.NewGray(image.Rect(5, -2, 5+w.Physical.Width, -2+w.Physical.Height))
	for y := 0; y < 51; y++ {
		for x := 0; x < 101; x++ {
			im.SetGray(5+12+x, -2+24+y, color.Gray{Y: 231})
		}
	}
	return im, ""
}

type ocrHost struct {
	testGUIHost
	recognize func(*image.Gray, string) (ports.OCRResult, ports.GUIError)
}

func (h ocrHost) Recognize(_, _ context.Context, im *image.Gray, lang string) (ports.OCRResult, ports.GUIError) {
	return h.recognize(im, lang)
}

func sampleOCR() (*ocrDesktop, ocrHost) {
	d := &ocrDesktop{w: ports.Window{Session: "test", ID: "42", PID: 810, Title: "private-title", Scale: 1.5,
		Physical: ports.Rect{X: -301, Y: -42, Width: 210, Height: 121}, Client: ports.Rect{X: -296, Y: -22, Width: 200, Height: 100}}}
	return d, ocrHost{testGUIHost: testGUIHost{d: d}}
}

func TestOCRPeerMCP(t *testing.T) {
	d, h := sampleOCR()
	h.recognize = func(im *image.Gray, lang string) (ports.OCRResult, ports.GUIError) {
		if lang != "zh-CN" || im.Rect != image.Rect(0, 0, 50, 25) || !bytes.Equal(im.Pix, bytes.Repeat([]byte{231}, 1250)) {
			return ports.OCRResult{}, "ERR_CAPTURE_INVALID"
		}
		zero := 0.0
		return ports.OCRResult{Engine: "test", Language: "zh-CN", Words: []ports.OCRWord{
			{Text: "订", Line: 1, Box: ports.Rect{Width: 2, Height: 3}},
			{Text: "单", Line: 1, Box: ports.Rect{X: 2, Width: 3, Height: 3}},
			{Text: "private-OCR", Line: 2, Box: ports.Rect{X: 10, Y: 5, Width: 10, Height: 10}, Confidence: &zero},
		}}, ""
	}
	b, target, _ := launchWithHost(t, h)
	a, controller, _ := launch(t)
	code := callJSON(t, target, "connection_code", map[string]any{})["code"]
	callJSON(t, controller, "hosts_add", map[string]any{"alias": "test", "code": code})
	const request = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"gui_ocr","arguments":{"host":"test","window":"42","pid":810,"region":[12,24,101,51],"max_edge":50}}}`
	raw := mcp.Respond(t.Context(), []byte(request), "test", controller.Call)
	var reply struct {
		Result struct{ Content []struct{ Text string } }
	}
	var payload struct {
		Text  string
		Words []struct {
			Point      *ports.Point
			Confidence *float64
		}
	}
	if json.Unmarshal(raw, &reply) != nil || len(reply.Result.Content) != 1 || json.Unmarshal([]byte(reply.Result.Content[0].Text), &payload) != nil ||
		payload.Text != "订单\nprivate-OCR" || len(payload.Words) != 3 || bytes.Contains(raw, []byte("data_base64")) || bytes.Contains(raw, []byte("private-title")) {
		t.Fatal("unexpected OCR payload")
	}
	last := payload.Words[2]
	if last.Point == nil || math.Abs(last.Point.X-(7+15*101.0/50)/200) > 1e-10 || math.Abs(last.Point.Y-(4+10*51.0/25)/100) > 1e-10 ||
		payload.Words[0].Confidence != nil || last.Confidence == nil || *last.Confidence != 0 || d.captures.Load() != 1 || d.calls != 0 {
		t.Fatal("incorrect mapping, score or side effects")
	}
	for _, e := range []*Engine{a, b} {
		events, err := e.log.Query(audit.Filter{Action: "gui_ocr"})
		records, _ := json.Marshal(events)
		if err != nil || len(events) != 1 || bytes.Contains(records, []byte("private-")) || bytes.Contains(records, []byte("订单")) || bytes.Contains(records, []byte("region")) {
			t.Fatal("missing or unsafe audit")
		}
	}
}

func TestOCRStrictReadOnly(t *testing.T) {
	d, h := sampleOCR()
	h.recognize = func(*image.Gray, string) (ports.OCRResult, ports.GUIError) { return ports.OCRResult{}, "" }
	e := New(h, t.TempDir(), "test")
	e.ctx = t.Context()
	const args = `{"window":"42","pid":810`
	call := func(extra string, want string) any {
		t.Helper()
		v, err := e.executeLocal(t.Context(), "gui_ocr", []byte(args+extra+"}"))
		if want == "" && err != nil || want != "" && (err == nil || err.Error() != want) {
			t.Fatal(extra, err)
		}
		return v
	}
	for _, extra := range []string{`,"region":[0,0,1]`, `,"region":[0,0,0,1]`, `,"region":[0,0,211,20]`, `,"region":[0,-1,4,5]`, `,"region":[0,null,5,5]`, `,"region":[0,0,5,5,6]`, `,"region":[0,0,9223372036854775807,2]`, `,"max_edge":0`, `,"timeout_ms":30001`, `,"pid":810`, `,"language":"eng+osd"`, `,"path":"x"`, `,"display":"d0"`, `,"command":"run"`, `,"action":"click"`} {
		call(extra, "ERR_INVALID_PARAMS")
	}
	d.w.PID++
	call("", "ERR_WINDOW_NOT_FOUND")
	d.w.PID--
	d.w.Physical.Width = 4097
	call("", "ERR_LIMIT")
	d.w.Physical.Width = 210
	if d.captures.Load() != 0 {
		t.Fatal("captured invalid request")
	}
	d.captureErr = "ERR_OS_PERMISSION_REQUIRED"
	call("", string(d.captureErr))
	d.captureErr = ""
	if got := call("", "").(result); got["text"] != "" || len(got["words"].([]result)) != 0 {
		t.Fatal("empty view")
	}
	for _, code := range []ports.GUIError{"ERR_OCR_LANGUAGE_MISSING", "ERR_UNAVAILABLE"} {
		h.recognize = func(*image.Gray, string) (ports.OCRResult, ports.GUIError) { return ports.OCRResult{}, code }
		e.native = h
		call("", string(code))
	}
	h.recognize = func(*image.Gray, string) (ports.OCRResult, ports.GUIError) {
		d.w.Client.X++
		return ports.OCRResult{}, ""
	}
	e.native = h
	call("", "ERR_CAPTURE_INVALID")
	e.native = fixture{}
	call("", "ERR_HEADLESS_DISPLAY")
}

func TestOCRBoxAndEncoding(t *testing.T) {
	d, _ := sampleOCR()
	crop := ports.Rect{Width: 210, Height: 121}
	word := ports.OCRWord{Line: 1, Text: "中文 + 50% ✓", Box: ports.Rect{Width: 10, Height: 8}}
	check := func() (result, error) {
		return ocrPayload(d.w, crop, 210, 121, ports.OCRResult{Words: []ports.OCRWord{word}})
	}
	v, err := check()
	if err != nil || v["words"].([]result)[0]["point"] != nil {
		t.Fatal("non-client point")
	}
	for _, s := range []string{"\ufffd", "\xff", "a\x00b"} {
		word.Text = s
		if _, err := check(); err != protocol.ErrEncoding {
			t.Fatal("encoding")
		}
	}
	word.Text = strings.Repeat("a", 65537)
	if _, err := check(); err != protocol.ErrLimit {
		t.Fatal("size")
	}
	word.Text = "one"
	word.Box.X = 208
	if _, err := check(); err != protocol.ErrParse {
		t.Fatal("bad box")
	}
}

func TestOCRTimeout(t *testing.T) {
	_, h := sampleOCR()
	release := make(chan struct{})
	defer close(release)
	h.recognize = func(*image.Gray, string) (ports.OCRResult, ports.GUIError) { <-release; return ports.OCRResult{}, "" }
	e := New(h, t.TempDir(), "test")
	e.ctx = t.Context()
	_, err := e.handleGUIOCR(t.Context(), []byte(`{"window":"42","pid":810,"timeout_ms":5}`))
	if err != protocol.ErrTimeout {
		t.Fatal(err)
	}
}

func TestOCRBudget(t *testing.T) {
	_, h := sampleOCR()
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	h.recognize = func(*image.Gray, string) (ports.OCRResult, ports.GUIError) {
		close(started)
		<-release
		return ports.OCRResult{}, ""
	}
	e := New(h, t.TempDir(), "test")
	e.ctx = t.Context()
	data := []byte(`{"window":"42","pid":810,"timeout_ms":1000}`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := e.handleGUIOCR(ctx, data); done <- err }()
	select {
	case <-started:
	case err := <-done:
		t.Fatal(err)
	}
	cancel()
	if err := <-done; err != protocol.ErrCancelled {
		t.Fatal(err)
	}
	if _, err := e.handleGUIOCR(t.Context(), data); err != protocol.ErrBusy {
		t.Fatal(err)
	}
}

type drainingOCRHost struct {
	testGUIHost
	started             atomic.Int32
	cancelled, terminal chan struct{}
}

func (h *drainingOCRHost) Recognize(ctx, lifetime context.Context, _ *image.Gray, _ string) (ports.OCRResult, ports.GUIError) {
	if h.started.Add(1) > 1 {
		return ports.OCRResult{Engine: "test"}, ""
	}
	<-ctx.Done()
	close(h.cancelled)
	select {
	case <-h.terminal:
	case <-lifetime.Done():
	}
	return ports.OCRResult{}, "ERR_CANCELLED"
}

func TestOCRTimeoutHoldsSlotUntilTerminal(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		_, fixture := sampleOCR()
		host := &drainingOCRHost{testGUIHost: fixture.testGUIHost, cancelled: make(chan struct{}), terminal: make(chan struct{})}
		e := New(host, dir, "test")
		lifetime, stop := context.WithCancel(t.Context())
		defer stop()
		e.ctx = lifetime
		request := []byte(`{"window":"42","pid":810,"mode":"basic","timeout_ms":20}`)
		start := time.Now()
		if _, err := e.handleGUIOCR(t.Context(), request); err != protocol.ErrTimeout || time.Since(start) != 20*time.Millisecond {
			t.Fatal("deadline", err)
		}
		<-host.cancelled
		time.Sleep(time.Minute)
		if _, err := e.handleGUIOCR(t.Context(), request); err != protocol.ErrBusy || host.started.Load() != 1 {
			t.Fatal("overlap after timeout", err)
		}
		close(host.terminal)
		synctest.Wait()
		if _, err := e.handleGUIOCR(t.Context(), request); err != nil || host.started.Load() != 2 {
			t.Fatal("slot not restored", err)
		}
		stop()
		if _, err := e.handleGUIOCR(t.Context(), request); err != protocol.ErrCancelled || host.started.Load() != 2 {
			t.Fatal("accepted after shutdown", err)
		}
	})
}
