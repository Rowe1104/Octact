package node

import (
	"context"
	"encoding/json"
	"image"
	"image/draw"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

func (e *Engine) handleGUIOCR(parent context.Context, data json.RawMessage) (any, error) {
	req, ok := protocol.ParseGUIOCR(data)
	if !ok {
		return nil, protocol.ErrParams
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(req.TimeoutMS)*time.Millisecond)
	defer cancel()
	if ctx.Err() != nil {
		return nil, waitError(ctx)
	}
	if e.ctx != nil && e.ctx.Err() != nil {
		return nil, protocol.ErrCancelled
	}
	// A synchronous window provider can outlive cancellation. Bound the caller's
	// wait, but keep the single node slot until the provider actually returns.
	if !e.ocrBusy.CompareAndSwap(false, true) {
		return nil, protocol.ErrBusy
	}
	type response struct {
		v   any
		err error
	}
	done := make(chan response, 1)
	go func() {
		v, err := e.recognizeWindow(ctx, req)
		e.ocrBusy.Store(false)
		done <- response{v, err}
	}()
	select {
	case <-ctx.Done():
		return nil, waitError(ctx)
	case r := <-done:
		if ctx.Err() != nil {
			return nil, waitError(ctx)
		}
		return r.v, r.err
	}
}

func (e *Engine) ocrWindow(ctx context.Context, d ports.Desktop, req protocol.GUIOCR) (ports.Window, error) {
	if reader, ok := d.(ports.PinnedWindowReader); ok {
		session, code := d.Session(ctx)
		if code != "" {
			return ports.Window{}, code
		}
		w, code := reader.PinnedWindow(ctx, session.Generation, req.Window, req.PID)
		if code != "" {
			return ports.Window{}, code
		}
		return w, nil
	}
	return e.resolveWindow(ctx, d, req.Window)
}

func (e *Engine) recognizeWindow(ctx context.Context, req protocol.GUIOCR) (any, error) {
	d, err := e.desktop()
	if err != nil {
		return nil, err
	}
	w, err := e.ocrWindow(ctx, d, req)
	if err != nil {
		return nil, err
	}
	if w.ID != req.Window || w.PID != req.PID {
		return nil, ports.GUIError("ERR_WINDOW_NOT_FOUND")
	}
	r := w.Physical
	if w.Minimized || r.Width <= 0 || r.Height <= 0 {
		return nil, ports.GUIError("ERR_CAPTURE_INVALID")
	}
	if r.Width > maxCapturePixels/r.Height {
		return nil, protocol.ErrLimit
	}
	crop := ports.Rect{Width: r.Width, Height: r.Height}
	if p := req.Region; p != nil {
		if p[0]+p[2] > r.Width || p[1]+p[3] > r.Height {
			return nil, protocol.ErrParams
		}
		crop = ports.Rect{X: p[0], Y: p[1], Width: p[2], Height: p[3]}
	}
	width, height := captureSize(crop.Width, crop.Height, req.MaxEdge)
	if max(width, height) > 4096 || width*height > 8<<20 {
		return nil, protocol.ErrLimit
	}
	if ctx.Err() != nil {
		return nil, waitError(ctx)
	}
	im, code := d.Capture(ctx, w)
	if code != "" {
		return nil, code
	}
	if im == nil || im.Bounds().Dx() != r.Width || im.Bounds().Dy() != r.Height {
		return nil, ports.GUIError("ERR_CAPTURE_INVALID")
	}
	if ctx.Err() != nil {
		return nil, waitError(ctx)
	}
	// Never expose a SubImage's backing buffer or row padding to an engine.
	gray := image.NewGray(image.Rect(0, 0, crop.Width, crop.Height))
	draw.Draw(gray, gray.Bounds(), im, im.Bounds().Min.Add(image.Pt(crop.X, crop.Y)), draw.Src)
	if width != crop.Width || height != crop.Height {
		small := image.NewGray(image.Rect(0, 0, width, height))
		draw.Draw(small, small.Bounds(), shrinkCapture(gray, width, height), image.Point{}, draw.Src)
		gray = small
	}
	if ctx.Err() != nil {
		return nil, waitError(ctx)
	}
	recognized, reason, err := e.recognizeFrame(ctx, req, gray)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, waitError(ctx)
	}
	current, err := e.ocrWindow(ctx, d, req)
	if err != nil {
		return nil, err
	}
	if current.ID != w.ID || current.PID != w.PID || current.Session != w.Session || current.Minimized || current.Physical != r || current.Client != w.Client || current.Scale != w.Scale {
		return nil, ports.GUIError("ERR_CAPTURE_INVALID")
	}
	payload, err := ocrPayload(current, crop, width, height, recognized)
	if err != nil {
		return nil, err
	}
	payload["requested_language"] = req.Language
	payload["requested_mode"] = req.Mode
	payload["selection_reason"] = reason
	return payload, nil
}

func ocrPayload(w ports.Window, crop ports.Rect, width, height int, ocr ports.OCRResult) (result, error) {
	units := ocr.Words
	if ocr.Segments != nil {
		units = ocr.Segments
	}
	if len(units) > ports.MaxOCRWords {
		return nil, protocol.ErrLimit
	}
	sx, sy := float64(width)/float64(crop.Width), float64(height)/float64(crop.Height)
	items := make([]result, 0, len(units))
	var text strings.Builder
	var last rune
	line := 0
	for _, word := range units {
		b, s := word.Box, word.Text
		if !utf8.ValidString(s) || strings.ContainsAny(s, "\x00\r\n\ufffd") {
			return nil, protocol.ErrEncoding
		}
		if strings.TrimSpace(s) == "" || word.Line < 1 || word.Line < line || word.Line > line+1 || b.X < 0 || b.Y < 0 || b.Width <= 0 || b.Height <= 0 || b.X > width-b.Width || b.Y > height-b.Height {
			return nil, protocol.ErrParse
		}
		if line != 0 {
			first, _ := utf8.DecodeRuneInString(s)
			if word.Line != line {
				text.WriteByte('\n')
			} else if !unicode.Is(unicode.Han, last) || !unicode.Is(unicode.Han, first) {
				text.WriteByte(' ')
			}
		}
		line = word.Line
		last, _ = utf8.DecodeLastRuneInString(s)
		text.WriteString(s)
		if text.Len() > 64<<10 {
			return nil, protocol.ErrLimit
		}
		item := result{"line": line, "text": s, "box": b}
		if c := word.Confidence; c != nil {
			if math.IsNaN(*c) || *c < 0 || *c > 100 {
				return nil, protocol.ErrParse
			}
			item["confidence"] = *c
		}
		// Map half-open edges, not pixel indices. The box center already
		// accounts for half a pixel. Origins can be negative on either axis.
		c := w.Client
		x := float64(w.Physical.X + crop.X - c.X)
		y := float64(w.Physical.Y + crop.Y - c.Y)
		left, right := x+float64(b.X)/sx, x+float64(b.X+b.Width)/sx
		top, bottom := y+float64(b.Y)/sy, y+float64(b.Y+b.Height)/sy
		if c.Width > 0 && c.Height > 0 && left >= 0 && top >= 0 && right <= float64(c.Width) && bottom <= float64(c.Height) {
			item["point"] = ports.Point{X: (left + right) / (2 * float64(c.Width)), Y: (top + bottom) / (2 * float64(c.Height))}
		}
		items = append(items, item)
	}
	window := windowPayload(w)
	delete(window, "title")
	out := result{"window": window, "region": crop, "width": width, "height": height, "scale_x": sx, "scale_y": sy, "language": ocr.Language, "engine": ocr.Engine, "text": text.String()}
	if ocr.Segments != nil {
		out["segments"], out["granularity"] = items, "segment"
		out["mode"] = "enhanced"
		out["confidence_kind"] = "ctc_mean_0_100"
	} else {
		out["words"], out["granularity"] = items, "word"
		out["mode"] = "basic"
		if ocr.Engine == "tesseract" {
			out["confidence_kind"] = "tesseract_tsv_0_100"
		}
	}
	return out, nil
}
