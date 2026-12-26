package guiprov

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/jpeg"

	p "octact/core/internal/protocol"
)

// Encode permits one encoding attempt. Never lower quality to fit the budget.
func Encode(ctx context.Context, frame image.Image, edge, q int) ([]byte, error) {
	if frame == nil || frame.Bounds().Empty() {
		return nil, p.Code("ERR_CAPTURE_INVALID")
	}
	r := frame.Bounds()
	w, h := r.Dx(), r.Dy()
	if w > 65535 || h > 65535 || edge < 64 || edge > 1280 || q < 30 || q > 90 {
		return nil, p.ErrLimit
	}
	if n := max(w, h); n > edge {
		w = max(1, w*edge/n)
		h = max(1, h*edge/n)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	var rgb uint32
	for y := range h {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		for x := range w {
			c := frame.At(r.Min.X+x*r.Dx()/w, r.Min.Y+y*r.Dy()/h)
			a, b, d, _ := c.RGBA()
			rgb |= a | b | d
			dst.Set(x, y, c)
		}
	}
	if rgb == 0 {
		return nil, p.Code("ERR_CAPTURE_INVALID")
	}
	var buf bytes.Buffer
	if jpeg.Encode(&buf, dst, &jpeg.Options{Quality: q}) != nil {
		return nil, p.Code("ERR_CAPTURE_INVALID")
	}
	if buf.Len() > p.MaxJPEG {
		return nil, p.ErrLimit
	}
	return buf.Bytes(), nil
}
func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
