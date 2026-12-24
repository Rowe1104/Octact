package protocol

import (
	"encoding/binary"
	"io"
)

const (
	MaxControl = 1 << 20
	MaxAttach  = 4096
	MaxChunk   = 64 << 10
	MaxLine    = 8192
)

// ReadControl and ReadAttach handle framing only. Decode the returned body
// using the expected kind or the call associated with the outstanding ID.
func ReadControl(r io.Reader) ([]byte, error) { return readFrame(r, MaxControl) }
func ReadAttach(r io.Reader) ([]byte, error)  { return readFrame(r, MaxAttach) }

func readFrame(r io.Reader, limit uint32) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > limit {
		return nil, ErrLimit
	}
	return readBody(r, n)
}

func readBody(r io.Reader, n uint32) ([]byte, error) {
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		if err == io.EOF {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return body, nil
}

// WriteControl and WriteAttach take already encoded bodies.
func WriteControl(w io.Writer, body []byte) error { return writeFrame(w, body, MaxControl) }
func WriteAttach(w io.Writer, body []byte) error  { return writeFrame(w, body, MaxAttach) }

func writeFrame(w io.Writer, body []byte, limit int) error {
	if len(body) == 0 || len(body) > limit {
		return ErrLimit
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(body)))
	if err := write(w, header[:]); err != nil {
		return err
	}
	return write(w, body)
}

func write(w io.Writer, b []byte) error {
	if len(b) == 0 {
		return nil
	}
	n, err := w.Write(b)
	if err == nil && n != len(b) {
		return io.ErrShortWrite
	}
	return err
}

func ReadAcceptance(r io.Reader) (bool, error) {
	var b [1]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return false, err
	}
	if b[0] > 1 {
		return false, ErrStream
	}
	return b[0] == 1, nil
}

func WriteAcceptance(w io.Writer, accepted bool) error {
	if accepted {
		return write(w, []byte{1})
	}
	return write(w, []byte{0})
}

type ChunkType byte

const (
	Data  ChunkType = 1
	End   ChunkType = 2
	Abort ChunkType = 3
)

func (t ChunkType) check(n uint32) error {
	switch t {
	case Data:
		if n == 0 || n > MaxChunk {
			return ErrLimit
		}
	case End, Abort:
		if n != 0 {
			return ErrStream
		}
	default:
		return ErrStream
	}
	return nil
}

func ReadChunk(r io.Reader) (ChunkType, []byte, error) {
	var header [5]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil, err
	}
	kind, n := ChunkType(header[0]), binary.BigEndian.Uint32(header[1:])
	if err := kind.check(n); err != nil {
		return 0, nil, err
	}
	b, err := readBody(r, n)
	if err != nil {
		return 0, nil, err
	}
	return kind, b, nil
}

func WriteChunk(w io.Writer, kind ChunkType, b []byte) error {
	if len(b) > MaxChunk {
		return ErrLimit
	}
	n := uint32(len(b))
	if err := kind.check(n); err != nil {
		return err
	}
	header := [5]byte{byte(kind)}
	binary.BigEndian.PutUint32(header[1:], n)
	if err := write(w, header[:]); err != nil {
		return err
	}
	return write(w, b)
}

func DecodeLogLine(b []byte) (string, error) {
	obj, err := parse(b, MaxChunk)
	if err != nil {
		return "", err
	}
	line, ok := obj["line"].(string)
	if len(obj) != 1 || !ok {
		return "", ErrStream
	}
	if len(line) > MaxLine {
		return "", ErrLimit
	}
	return line, nil
}

func EncodeLogLine(line string) ([]byte, error) {
	if len(line) > MaxLine {
		return nil, ErrLimit
	}
	return encode(Object{"line": line}, func(b []byte) (Object, error) {
		_, err := DecodeLogLine(b)
		return nil, err
	})
}
