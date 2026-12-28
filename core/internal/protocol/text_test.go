package protocol

import (
	"bytes"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

func TestStrictOutput(t *testing.T) {
	const s = "中文 😀\n引号\" \\ e\u0301"
	gb, _ := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(s))
	le, _ := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(s))
	be, _ := unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(s))
	for _, tc := range []struct {
		name string
		b    []byte
	}{
		{"", []byte(s)}, {"utf-8", []byte("\xef\xbb\xbf" + s)}, {"gb18030", gb}, {"", le}, {"", be}, {"utf-16le", le[2:]}, {"utf-16be", be[2:]},
	} {
		for step := 1; step <= len(tc.b); step++ {
			d, err := NewTextDecoder(tc.name)
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			for i := 0; i < len(tc.b); i += step {
				b, err := d.Push(tc.b[i:min(len(tc.b), i+step)], false)
				if err != nil {
					t.Fatalf("%s step %d: %v", tc.name, step, err)
				}
				out.Write(b)
			}
			last, err := d.Push(nil, true)
			out.Write(last)
			if err != nil || out.String() != s {
				t.Fatal(tc.name, step, err)
			}
		}
	}
}

func TestStrictFailures(t *testing.T) {
	for _, tc := range []struct{ name, b string }{
		{"", "\xed\xa0\x80"}, {"", "\xe4\xb8"}, {"", "\ufffd"}, {"utf16le", "\x00\xd8"}, {"utf16be", "\xdc\x00"}, {"utf16le", "\xfd\xff"}, {"utf16le", "\x00"}, {"gb18030", "\x81\x3a\x81\x30"}, {"gb18030", "\x80"}, {"gb18030", "\x81"}, {"gb18030", "\xff"}, {"utf8", "\xff\xfeA\x00"}, {"oem", "a"},
	} {
		d, err := NewTextDecoder(tc.name)
		if err == nil {
			_, err = d.Push([]byte(tc.b), true)
		}
		if err != ErrEncoding {
			t.Errorf("%s %x: %v", tc.name, tc.b, err)
		}
	}
}

func TestDecodeConsoleNoReplacementChar(t *testing.T) {
	if got := DecodeConsole([]byte("中文 UTF-8 OK\n")); got != "中文 UTF-8 OK\n" {
		t.Fatalf("utf8: %q", got)
	}
	gb, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("系统找不到指定的路径。"))
	if err != nil {
		t.Fatal(err)
	}
	if got := DecodeConsole(gb); got != "系统找不到指定的路径。" {
		t.Fatalf("gb18030: %q", got)
	}
	mixed := []byte{0x41, 0x80, 0xff, 0x42}
	got := DecodeConsole(mixed)
	if !strings.Contains(got, `\x80`) || !strings.Contains(got, `\xff`) || strings.ContainsRune(got, '\uFFFD') {
		t.Fatalf("mixed invalid bytes: %q", got)
	}
}
