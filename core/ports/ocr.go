package ports

import (
	"context"
	"image"
	"io"
)

// OCRHost receives only the requested, tightly packed Gray8 crop. Words are
// in reading order, with one-based line numbers and half-open image boxes.
type OCRHost interface {
	Recognize(context.Context, *image.Gray, string) (OCRResult, GUIError)
}

const MaxOCRWords = 4096

type OCRResult struct {
	Engine, Language string
	Words            []OCRWord
	// A non-nil Segments slice is an alternative to Words. Each box
	// covers the entire recognized segment, even if it contains spaces.
	Segments []OCRWord
	// Set only for a missing engine/language detected before inference.
	BasicUnavailable bool
}

type OCRWord struct {
	Text       string
	Line       int
	Box        Rect
	Confidence *float64 // engine score on a 0..100 scale, absent when unavailable
}

// OCRHelperHost starts only the fixed binary in the verified desktop distribution.
// Stop must interrupt pending reads/writes, reap the process and be safe
// to invoke concurrently with itself.
type OCRHelperHost interface {
	StartOCRHelper(dir string) (*OCRPipe, error)
}
type OCRPipe struct {
	io.Reader
	io.Writer
	Stop func()
}
