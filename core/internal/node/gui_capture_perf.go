package node

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"

	"octact/core/internal/protocol"
)

type CaptureOptions struct {
	MaxEdge int    `json:"max_edge,omitempty"`
	Format  string `json:"format,omitempty"`
	Quality int    `json:"quality,omitempty"`
}

const (
	// Match the native frame budget. Leave room for base64 and geometry
	// under the 32 MiB RPC and MCP response ceilings.
	maxCapturePixels = 24 << 20
	maxCaptureBytes  = 23 << 20
)

type captureBuffer struct{ buf bytes.Buffer }

func (b *captureBuffer) Write(p []byte) (int, error) {
	if len(p) > maxCaptureBytes-b.buf.Len() {
		return 0, protocol.ErrLimit
	}
	return b.buf.Write(p)
}

func captureSize(w, h, edge int) (int, int) {
	width, height := w, h
	long := max(w, h)
	if edge > 0 && edge < long {
		width = max(1, (w*edge+long/2)/long)
		height = max(1, (h*edge+long/2)/long)
	}
	return width, height
}

func captureResult(im image.Image, out result, opts CaptureOptions) (any, error) {
	if opts.MaxEdge < 0 || opts.MaxEdge > 16384 || opts.Quality < 0 || opts.Quality > 100 ||
		opts.Quality != 0 && opts.Format != "jpeg" || opts.Format != "" && opts.Format != "png" && opts.Format != "jpeg" {
		return nil, protocol.ErrParams
	}
	if im == nil || im.Bounds().Empty() || out == nil {
		return nil, protocol.ErrIO
	}
	b := im.Bounds()
	w, h := b.Dx(), b.Dy()
	// An overflowed extent is invalid even if the rectangle isn't empty.
	if w <= 0 || h <= 0 || w > maxCapturePixels/h {
		return nil, protocol.ErrLimit
	}
	width, height := captureSize(w, h, opts.MaxEdge)
	long := max(w, h)
	if width >= 1<<16 || height >= 1<<16 {
		return nil, protocol.ErrLimit
	}
	if width != w || height != h {
		im = shrinkCapture(im, width, height)
	}
	var encoded captureBuffer
	var err error
	mime := "image/png"
	if opts.Format == "jpeg" {
		mime = "image/jpeg"
		quality := opts.Quality
		if quality == 0 {
			quality = 85
		}
		err = jpeg.Encode(&encoded, im, &jpeg.Options{Quality: quality})
	} else {
		err = png.Encode(&encoded, im)
	}
	if err == protocol.ErrLimit {
		return nil, err
	}
	if err != nil {
		return nil, protocol.ErrIO
	}
	out["width"], out["height"] = width, height
	out["mime"] = mime
	out["data_base64"] = base64.StdEncoding.EncodeToString(encoded.buf.Bytes())
	// scale is the long-edge ratio. For exact pixel centers use
	// (x+0.5)/scale_x and (y+0.5)/scale_y from the physical top left.
	out["scale"] = float64(max(width, height)) / float64(long)
	out["scale_x"] = float64(width) / float64(w)
	out["scale_y"] = float64(height) / float64(h)
	return out, nil
}

// Area-average premultiplied colors so thin strokes survive downsampling.
// Measure overlap in integer units: each source pixel spans dw by dh, each
// destination pixel spans sw by sh. Products fit in 64 bits on supported CPUs.
func shrinkCapture(src image.Image, dw, dh int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	// Native captures implement RGBA64Image; avoid boxing every pixel.
	at := func(x, y int) color.RGBA64 {
		r, g, b, a := src.At(x, y).RGBA()
		return color.RGBA64{R: uint16(r), G: uint16(g), B: uint16(b), A: uint16(a)}
	}
	if fast, ok := src.(image.RGBA64Image); ok {
		at = fast.RGBA64At
	}
	div := uint64(sw*sh) * 257
	channel := func(sum uint64) uint8 { return uint8((sum + div/2) / div) }
	for y := 0; y < dh; y++ {
		top, bottom := y*sh, (y+1)*sh
		for x := 0; x < dw; x++ {
			left, right := x*sw, (x+1)*sw
			var red, green, blue, alpha uint64
			for sy := top / dh; sy*dh < bottom; sy++ {
				dy := min(bottom, (sy+1)*dh) - max(top, sy*dh)
				for sx := left / dw; sx*dw < right; sx++ {
					dx := min(right, (sx+1)*dw) - max(left, sx*dw)
					weight := uint64(dx * dy)
					c := at(b.Min.X+sx, b.Min.Y+sy)
					red += uint64(c.R) * weight
					green += uint64(c.G) * weight
					blue += uint64(c.B) * weight
					alpha += uint64(c.A) * weight
				}
			}
			dst.SetRGBA(x, y, color.RGBA{R: channel(red), G: channel(green), B: channel(blue), A: channel(alpha)})
		}
	}
	return dst
}
