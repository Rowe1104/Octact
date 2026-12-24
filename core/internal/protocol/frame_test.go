package protocol

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

type shortWriter struct{}

func (shortWriter) Write(b []byte) (int, error) { return len(b) - 1, nil }

func TestFraming(t *testing.T) {
	for _, spec := range []struct {
		max   int
		read  func(io.Reader) ([]byte, error)
		write func(io.Writer, []byte) error
	}{{MaxControl, ReadControl, WriteControl}, {MaxAttach, ReadAttach, WriteAttach}} {
		var wire bytes.Buffer
		body := bytes.Repeat([]byte{'x'}, spec.max)
		for _, invalid := range [][]byte{nil, make([]byte, spec.max+1)} {
			if err := spec.write(&wire, invalid); err != ErrLimit || wire.Len() != 0 {
				t.Fatal(err)
			}
		}
		if err := spec.write(&wire, body); err != nil {
			t.Fatal(err)
		}
		got, err := spec.read(&wire)
		if err != nil || !bytes.Equal(got, body) {
			t.Fatal(err)
		}
		for _, b := range [][]byte{{0, 0, 0, 0}, {255, 255, 255, 255}, {0, 0, 0}, {0, 0, 0, 1}, {0, 0, 0, 2, 1}} {
			if _, err := spec.read(bytes.NewReader(b)); err == nil {
				t.Error(b)
			}
		}
		if err := spec.write(shortWriter{}, body); !errors.Is(err, io.ErrShortWrite) {
			t.Error(err)
		}
	}
	body, err := ReadControl(iotest.OneByteReader(bytes.NewReader([]byte{0, 0, 0, 2, '{', '}'})))
	if string(body) != "{}" || err != nil {
		t.Fatal(err)
	}
	if _, err := ReadAttach(bytes.NewReader([]byte{0, 0, 16, 1})); err != ErrLimit {
		t.Fatal(err)
	}
}

func TestChunks(t *testing.T) {
	var wire bytes.Buffer
	for _, accept := range []bool{false, true} {
		if err := WriteAcceptance(&wire, accept); err != nil {
			t.Fatal(err)
		}
		if got, err := ReadAcceptance(&wire); err != nil || got != accept {
			t.Fatal(got, err)
		}
	}
	if _, err := ReadAcceptance(bytes.NewReader([]byte{2})); err != ErrStream {
		t.Fatal(err)
	}
	for _, k := range []ChunkType{Data, End, Abort} {
		var body []byte
		if k == Data {
			body = bytes.Repeat([]byte{0, 255}, MaxChunk/2)
		}
		if err := WriteChunk(&wire, k, body); err != nil {
			t.Fatal(err)
		}
		got, b, err := ReadChunk(iotest.OneByteReader(&wire))
		if err != nil || got != k || !bytes.Equal(b, body) {
			t.Fatal(k, err)
		}
	}
	for _, b := range [][]byte{
		{1, 0, 0, 0, 0}, {1, 0, 1, 0, 1}, {2, 0, 0, 0, 1, 0}, {3, 0, 0, 0, 1, 0}, {4, 0, 0, 0, 0}, {1, 0, 0}, {1, 0, 0, 0, 2, 0},
	} {
		if _, _, err := ReadChunk(bytes.NewReader(b)); err == nil {
			t.Error(b)
		}
	}
	if WriteChunk(&wire, Data, nil) == nil || WriteChunk(&wire, End, []byte("x")) == nil || WriteChunk(&wire, Data, make([]byte, MaxChunk+1)) == nil || wire.Len() != 0 {
		t.Fatal("wrote invalid chunk")
	}
}

func TestLogLines(t *testing.T) {
	line := strings.Repeat("👋", MaxLine/4)
	b, err := EncodeLogLine(line)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := DecodeLogLine(b); got != line || err != nil {
		t.Fatal(err)
	}
	if _, err := EncodeLogLine(line + "x"); err != ErrLimit {
		t.Fatal(err)
	}
	for _, s := range []string{`{"line":""}{}`, `{"line":null}`, `{"line":"x","other":1}`, `{"line":"` + line + `x"}`} {
		if _, err := DecodeLogLine([]byte(s)); err == nil {
			t.Error("invalid line accepted")
		}
	}
}

func FuzzChunk(f *testing.F) {
	f.Add([]byte{1, 0, 0, 0, 1, 0})
	f.Add([]byte{2, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		r := bytes.NewReader(b)
		kind, body, err := ReadChunk(r)
		if err != nil {
			return
		}
		var w bytes.Buffer
		if err := WriteChunk(&w, kind, body); err != nil || !bytes.Equal(w.Bytes(), b[:len(b)-r.Len()]) {
			t.Fatal(err)
		}
	})
}
