package main

import (
	"image"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"octact/core/ports"
)

const tsvHeader = "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext"

// Only an actual page with no words means "no text". A blank stream,
// partial record or unsupported renderer must never be reported as success.
func parseTSV(data string, frame image.Rectangle) ([]ports.OCRWord, ports.GUIError) {
	if !utf8.ValidString(data) || strings.ContainsRune(data, utf8.RuneError) {
		return nil, "ERR_ENCODING"
	}
	rows, ok := strings.CutPrefix(data, tsvHeader+"\n")
	if !ok || !strings.HasSuffix(rows, "\n") {
		return nil, "ERR_PARSE"
	}
	var words []ports.OCRWord
	var prev [3]int
	page, line := false, 0
	for row := range strings.SplitSeq(strings.TrimSuffix(rows, "\n"), "\n") {
		fields := strings.SplitN(row, "\t", 12)
		if len(fields) != 12 {
			return nil, "ERR_PARSE"
		}
		var v [10]int
		for i := range v {
			n, err := strconv.ParseInt(fields[i], 10, 32)
			if err != nil || n < 0 {
				return nil, "ERR_PARSE"
			}
			v[i] = int(n)
		}
		if v[0] < 1 || v[0] > 5 || v[1] != 1 || !page && v[0] != 1 {
			return nil, "ERR_PARSE"
		}
		if v[0] == 1 {
			if page || v[8] != frame.Dx() || v[9] != frame.Dy() {
				return nil, "ERR_PARSE"
			}
			page = true
		}
		if v[0] != 5 {
			continue
		}
		score, err := strconv.ParseFloat(fields[10], 64)
		if err != nil || math.IsNaN(score) || score > 100 || score < 0 && score != -1 {
			return nil, "ERR_PARSE"
		}
		if v[8] == 0 || v[9] == 0 || v[6] > frame.Dx()-v[8] || v[7] > frame.Dy()-v[9] {
			return nil, "ERR_PARSE"
		}
		// Empty words still have to be well-formed, but neither consume the
		// word budget nor advance the last visible line.
		if strings.TrimSpace(fields[11]) == "" {
			continue
		}
		if len(words) >= ports.MaxOCRWords {
			return nil, "ERR_LIMIT"
		}
		key := [3]int{v[2], v[3], v[4]}
		if line == 0 || prev != key {
			line++
			prev = key
		}
		word := ports.OCRWord{Line: line, Text: fields[11], Box: ports.Rect{X: v[6], Y: v[7], Width: v[8], Height: v[9]}}
		if score >= 0 {
			word.Confidence = &score
		}
		words = append(words, word)
	}
	if !page {
		return nil, "ERR_PARSE"
	}
	return words, ""
}
