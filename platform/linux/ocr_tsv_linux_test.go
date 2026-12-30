package main

import (
	"image"
	"strings"
	"testing"

	"octact/core/ports"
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

func TestOCRTSVBlankWords(t *testing.T) {
	frame := image.Rect(0, 0, 120, 30)
	const page = tsvHeader + "\n1\t1\t0\t0\t0\t0\t0\t0\t120\t30\t-1\t\n"
	const first = "5\t1\t1\t1\t1\t1\t3\t2\t15\t10\t93.5\t中文\n"
	const blank = "5\t1\t1\t1\t2\t1\t3\t2\t15\t10\t-1\t \u3000 \n"
	const empty = "5\t1\t1\t1\t2\t2\t3\t2\t15\t10\t0\t\n"
	const next = "5\t1\t1\t1\t3\t1\t1\t15\t15\t10\t86\tA B\n"
	for _, rows := range []string{blank + empty, strings.Repeat(blank, ports.MaxOCRWords+1)} {
		if words, code := parseTSV(page+rows, frame); code != "" || len(words) != 0 {
			t.Fatalf("blank rows: %s words=%d", code, len(words))
		}
		words, code := parseTSV(page+first+rows+next, frame)
		if code != "" || len(words) != 2 || words[0].Line != 1 || words[1].Line != 2 || words[1].Text != "A B" {
			t.Fatalf("mixed rows: %s words=%d", code, len(words))
		}
	}
	for _, bad := range []string{strings.Replace(blank, "-1", "NaN", 1), strings.Replace(blank, "-1", "101", 1), strings.Replace(blank, "-1", "-2", 1),
		strings.Replace(blank, "15", "x", 1), strings.Replace(blank, "15", "0", 1), strings.Replace(blank, "15", "120", 1), strings.Replace(blank, "10", "31", 1)} {
		if _, code := parseTSV(page+bad, frame); code != "ERR_PARSE" {
			t.Fatalf("malformed blank accepted: %q (%s)", bad, code)
		}
	}
	if _, code := parseTSV(page+strings.Repeat(first, ports.MaxOCRWords+1), frame); code != "ERR_LIMIT" {
		t.Fatal("word budget bypassed", code)
	}
}
