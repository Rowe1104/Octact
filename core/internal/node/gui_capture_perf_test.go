package node

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"

	"octact/core/internal/protocol"
)

func readCapture(t testing.TB, src image.Image, opt CaptureOptions) result {
	t.Helper()
	v, err := captureResult(src, result{"window": windowPayload(perfWindow())}, opt)
	if err != nil {
		t.Fatal(err)
	}
	return v.(result)
}

func decodeCapture(t *testing.T, v result) image.Image {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(v["data_base64"].(string))
	if err != nil {
		t.Fatal(err)
	}
	im, format, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if v["mime"] != "image/"+format || v["width"] != im.Bounds().Dx() || v["height"] != im.Bounds().Dy() {
		t.Fatal("encoded image differs from metadata")
	}
	return im
}

func TestCaptureResultFormats(t *testing.T) {
	src := image.NewRGBA(image.Rect(-5, 31, 8, 38))
	for y := 31; y < 38; y++ {
		for x := -5; x < 8; x++ {
			src.SetRGBA(x, y, color.RGBA{R: uint8(x * 15), G: uint8(y * 8), A: 255})
		}
	}
	var legacy bytes.Buffer
	if err := png.Encode(&legacy, src); err != nil {
		t.Fatal(err)
	}
	for _, opt := range []CaptureOptions{{}, {Format: "png", MaxEdge: 20}} {
		got := readCapture(t, src, opt)
		if got["data_base64"] != base64.StdEncoding.EncodeToString(legacy.Bytes()) || got["scale"] != 1.0 || got["window"] == nil || got["mime"] != "image/png" {
			t.Fatal("full-size PNG changed")
		}
		decodeCapture(t, got)
	}
	v, err := captureResult(src, result{"display": "d"}, CaptureOptions{Format: "jpeg", MaxEdge: 5})
	if err != nil {
		t.Fatal(err)
	}
	got := v.(result)
	if got["mime"] != "image/jpeg" || got["width"] != 5 || got["height"] != 3 || got["scale"] != 5.0/13 || got["scale_x"] != 5.0/13 || got["scale_y"] != 3.0/7 || got["display"] != "d" {
		t.Fatal(got)
	}
	decodeCapture(t, got)
	for _, q := range []int{1, 85, 100} {
		j := readCapture(t, src, CaptureOptions{Format: "jpeg", MaxEdge: 5, Quality: q})
		if (j["data_base64"] == got["data_base64"]) != (q == 85) {
			t.Fatalf("quality %d", q)
		}
	}
	tall := image.NewGray(image.Rect(2, 3, 3, 104))
	got = readCapture(t, tall, CaptureOptions{MaxEdge: 2})
	if got["width"] != 1 || got["height"] != 2 || got["scale"] != 2.0/101 || got["scale_x"] != 1.0 || got["scale_y"] != 2.0/101 {
		t.Fatal(got)
	}
}

func TestCaptureAreaAndOrigin(t *testing.T) {
	src := image.NewRGBA(image.Rect(-9, 8, -6, 9))
	src.SetRGBA(-9, 8, color.RGBA{R: 255, A: 255})
	src.SetRGBA(-8, 8, color.RGBA{G: 255, A: 255})
	src.SetRGBA(-7, 8, color.RGBA{B: 255, A: 255})
	for _, im := range []image.Image{src, struct{ image.Image }{src}} {
		got := decodeCapture(t, readCapture(t, im, CaptureOptions{MaxEdge: 2}))
		for x, want := range []color.RGBA{{R: 170, G: 85, A: 255}, {G: 85, B: 170, A: 255}} {
			if c := color.RGBAModel.Convert(got.At(x, 0)); c != want {
				t.Fatalf("x=%d got %v want %v", x, c, want)
			}
		}
	}
	src.SetRGBA(-8, 8, color.RGBA{})
	// Check the exact premultiplied mean before PNG converts to straight
	// alpha. Converting back can lose one unit of color at 8-bit depth.
	got := shrinkCapture(src, 1, 1)
	if c := color.RGBAModel.Convert(got.At(0, 0)); c != (color.RGBA{R: 85, B: 85, A: 170}) {
		t.Fatal(c)
	}
	decoded := decodeCapture(t, readCapture(t, src, CaptureOptions{MaxEdge: 1}))
	_, _, _, alpha := decoded.At(0, 0).RGBA()
	if alpha != 170*257 {
		t.Fatal(alpha)
	}
}

func TestCaptureResultErrors(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 1, 1))
	for _, opt := range []CaptureOptions{
		{MaxEdge: -1}, {MaxEdge: 16385}, {Format: "jpg"}, {Format: "jpeg", Quality: 101},
		{Format: "jpeg", Quality: -1}, {Format: "png", Quality: 1}, {Quality: 90},
	} {
		if v, err := captureResult(src, result{}, opt); v != nil || err != protocol.ErrParams {
			t.Fatal(opt, v, err)
		}
	}
	for _, im := range []image.Image{nil, &image.RGBA{}} {
		if v, err := captureResult(im, result{}, CaptureOptions{}); v != nil || err != protocol.ErrIO {
			t.Fatal(v, err)
		}
	}
	for _, rect := range []image.Rectangle{image.Rect(0, 0, 8000, 8000), image.Rect(math.MinInt, 0, math.MaxInt, 1), image.Rect(0, 0, 65536, 1)} {
		out := result{}
		if v, err := captureResult(&image.RGBA{Rect: rect}, out, CaptureOptions{}); v != nil || err != protocol.ErrLimit || len(out) != 0 {
			t.Fatal(v, err)
		}
	}
	var buf captureBuffer
	if _, err := buf.Write(make([]byte, maxCaptureBytes+1)); err != protocol.ErrLimit || buf.buf.Len() != 0 {
		t.Fatal(err)
	}
}
