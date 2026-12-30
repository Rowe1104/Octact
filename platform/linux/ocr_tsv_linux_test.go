package main

import (
	"image"
	"strings"
	"testing"
)

func TestOCRTSV(t *testing.T) {
	frame := image.Rect(0, 0, 120, 30)
	const page = tsvHeader + "\n1\t1\t0\t0\t0\t0\t0\t0\t120\t30\t-1\t\n"
	const one = "5\t1\t1\t1\t1\t1\t3\t2\t15\t10\t93.5\t中文\n"
	const two = "5\t1\t2\t1\t1\t1\t1\t15\t15\t10\t-1\tNext\n"
	words, code := parseTSV(page+one+two, frame)
	if code != "" || len(words) != 2 || words[0].Text != "中文" || words[0].Box.X != 3 || words[0].Confidence == nil || *words[0].Confidence != 93.5 || words[1].Confidence != nil || words[1].Line != 2 {
		t.Fatal(code)
	}
	if words, code = parseTSV(page, frame); code != "" || len(words) != 0 {
		t.Fatal("empty page")
	}
	for _, bad := range []string{"", tsvHeader + "\n", page + "partial", page + strings.Replace(one, "93.5", "NaN", 1), page + one + "\xff\n", page + page} {
		if _, code = parseTSV(bad, frame); code == "" {
			t.Fatal("bad TSV accepted")
		}
	}
}
