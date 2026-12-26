package ptyprov

import (
	"io"
	"sync"
	"unicode/utf8"

	"octact/core/internal/protocol"
)

const capacity = 1 << 20

// Single producer. end counts only complete UTF-8 bytes. Readers never
// advance one another, and the physical start can be inside a rune.
type ring struct {
	mu      sync.Mutex
	buf     [capacity]byte
	end     int
	eof     bool
	err     error
	changed chan struct{}
}

func (r *ring) append(data []byte, err error) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.end+len(data) > 2147483647 {
		err = protocol.ErrLimit
		data = nil
	}
	n := copy(r.buf[r.end%capacity:], data)
	copy(r.buf[:], data[n:])
	r.end += len(data)
	if err == io.EOF {
		r.eof = true
	} else {
		r.err = err
	}
	close(r.changed)
	r.changed = make(chan struct{})
	return err == nil
}

func (r *ring) read(offset, limit int) (protocol.Object, <-chan struct{}, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, nil, r.err
	}
	if offset > r.end || offset < r.end-capacity {
		return nil, nil, protocol.ErrLimit
	}
	if offset == r.end && !r.eof {
		return nil, r.changed, nil
	}
	end := min(offset+limit, r.end)
	for end < r.end && end > offset && !utf8.RuneStart(r.buf[end%capacity]) {
		end--
	}
	if offset < r.end && (offset == end || !utf8.RuneStart(r.buf[offset%capacity])) {
		return nil, nil, protocol.ErrLimit
	}
	data := make([]byte, end-offset)
	n := copy(data, r.buf[offset%capacity:])
	copy(data[n:], r.buf[:])
	return protocol.Object{"text": string(data), "next_offset": end, "eof": r.eof && end == r.end}, nil, nil
}

func (t *terminal) pump() {
	defer close(t.drained)
	var buf [32768]byte
	tail := 0
	for {
		n, err := t.host.Read(buf[tail:])
		data := buf[:tail+n]
		complete := 0
		for complete < len(data) && utf8.FullRune(data[complete:]) {
			ch, size := utf8.DecodeRune(data[complete:])
			if ch == utf8.RuneError {
				t.output.append(nil, protocol.ErrEncoding)
				return
			}
			complete += size
		}
		if err != nil {
			if complete < len(data) {
				err = protocol.ErrEncoding
			} else if err != io.EOF {
				err = protocol.Code("ERR_IO")
			}
		}
		if complete > 0 || err != nil {
			if !t.output.append(data[:complete], err) {
				return
			}
		}
		tail = copy(buf[:], data[complete:])
	}
}
