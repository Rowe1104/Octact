package node

import (
	"context"
	"encoding/binary"
	"image"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

const ocrIdle = 30 * time.Second

type ocrRuntime struct {
	mu     sync.Mutex
	pipe   *ports.OCRPipe
	dir    string
	timer  *time.Timer
	closed bool
}

func (r *ocrRuntime) stopLocked() {
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	if r.pipe != nil {
		r.pipe.Stop()
		r.pipe = nil
	}
}
func (r *ocrRuntime) shutdown() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.stopLocked()
}

func (r *ocrRuntime) run(ctx, lifetime context.Context, host ports.OCRHelperHost, dir string, gray *image.Gray) (ports.OCRResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out ports.OCRResult
	if r.closed || lifetime.Err() != nil || ctx.Err() != nil {
		return out, protocol.ErrCancelled
	}
	if r.dir != dir {
		r.stopLocked()
	}
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	fresh := r.pipe == nil
	if fresh {
		p, err := host.StartOCRHelper(dir)
		if err != nil {
			return out, protocol.ErrUnavailable
		}
		r.dir, r.pipe = dir, p
	}
	// Terminating the process unblocks synchronous pipe IO on both platforms.
	stopCall := context.AfterFunc(ctx, r.pipe.Stop)
	stopNode := context.AfterFunc(lifetime, r.pipe.Stop)
	segments, err := exchangeOCR(r.pipe, gray, fresh)
	okCall, okNode := stopCall(), stopNode()
	if !okCall || !okNode || ctx.Err() != nil || lifetime.Err() != nil {
		err = waitError(ctx)
	}
	if err != nil {
		r.stopLocked()
		return out, err
	}
	// A previous timer callback may already be waiting on the lock.
	var timer *time.Timer
	timer = time.AfterFunc(ocrIdle, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.timer == timer {
			r.stopLocked()
		}
	})
	r.timer = timer
	return ports.OCRResult{Engine: "PP-OCRv6_small", Language: "multilingual", Segments: segments}, nil
}

func readOCRStatus(reader io.Reader, expected uint32) error {
	var status uint32
	if binary.Read(reader, binary.LittleEndian, &status) != nil {
		if expected == 0 {
			return protocol.ErrIO
		}
		return protocol.ErrUnavailable
	}
	if status == expected {
		return nil
	}
	switch status {
	case 1:
		return protocol.ErrUnavailable
	case 2:
		return protocol.ErrLimit
	case 3:
		return ports.GUIError("ERR_OCR_LANGUAGE_MISSING")
	case 4:
		return protocol.ErrIO
	}
	return protocol.ErrParse
}

// OCR1: little-endian ready marker, then (width,height,Gray8) ->
// (status,count,[x,y,width,height,score-millionths,byte-length,UTF-8]...).
// One outstanding frame per node. Any error poisons the stream.
func exchangeOCR(pipe *ports.OCRPipe, gray *image.Gray, fresh bool) ([]ports.OCRWord, error) {
	if fresh {
		if err := readOCRStatus(pipe, 0x3152434f); err != nil {
			return nil, err
		}
	}
	w, h := gray.Rect.Dx(), gray.Rect.Dy()
	if w <= 0 || h <= 0 || max(w, h) > 4096 || w*h > 8<<20 || gray.Stride != w || len(gray.Pix) != w*h {
		return nil, protocol.ErrLimit
	}
	if binary.Write(pipe, binary.LittleEndian, [2]uint32{uint32(w), uint32(h)}) != nil {
		return nil, protocol.ErrIO
	}
	if n, err := pipe.Write(gray.Pix); err != nil || n != len(gray.Pix) {
		return nil, protocol.ErrIO
	}
	if err := readOCRStatus(pipe, 0); err != nil {
		return nil, err
	}
	var count uint32
	if binary.Read(pipe, binary.LittleEndian, &count) != nil {
		return nil, protocol.ErrIO
	}
	if count > 512 {
		return nil, protocol.ErrLimit
	}
	segments := make([]ports.OCRWord, count)
	budget := 65536
	for i := range segments {
		var fields [6]uint32
		if binary.Read(pipe, binary.LittleEndian, &fields) != nil {
			return nil, protocol.ErrIO
		}
		x, y, width, height := int(fields[0]), int(fields[1]), int(fields[2]), int(fields[3])
		if width == 0 || height == 0 || x+width > w || y+height > h || fields[4] > 1000000 || fields[5] == 0 {
			return nil, protocol.ErrParse
		}
		budget -= int(fields[5]) + 1
		if budget < 0 {
			return nil, protocol.ErrLimit
		}
		data := make([]byte, fields[5])
		if _, err := io.ReadFull(pipe, data); err != nil {
			return nil, protocol.ErrIO
		}
		text := string(data)
		if !utf8.Valid(data) || strings.ContainsAny(text, "\x00\r\n\ufffd") || strings.TrimSpace(text) == "" {
			return nil, protocol.ErrEncoding
		}
		score := float64(fields[4]) / 10000
		segments[i] = ports.OCRWord{Text: text, Line: i + 1, Box: ports.Rect{X: x, Y: y, Width: width, Height: height}, Confidence: &score}
	}
	return segments, nil
}
