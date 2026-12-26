// Package ipc implements the platform-independent Octact local IPC framing,
// multiplexing, invite reveal, B/C message stubs, and Phase 1 safety indicator gate.
package ipc

import (
	"encoding/binary"
	"io"
	"time"

	"octact/core/internal/protocol"
)

// FrameKind identifies the payload type in a local IPC frame header.
type FrameKind byte

const (
	KindJSON   FrameKind = 1
	KindBinary FrameKind = 2
	KindEnd    FrameKind = 3
)

const (
	HeaderSize = 9 // len:u32be | kind:u8 | channel:u32be

	MaxJSON        = 1 << 20          // 1 MiB
	MaxBinary      = 64 << 10         // 64 KiB
	MaxCaptureBlob = protocol.MaxJPEG // business cap also applies at the IPC boundary
	MaxSyncBlob    = 512 << 20        // 512 MiB sync blob limit

	MaxInFlight       = 16
	StreamQueueChunks = 4

	DefaultHandshakeTimeout   = 3 * time.Second
	DefaultPingInterval       = 5 * time.Second
	DefaultIdleTimeout        = 15 * time.Second
	DefaultStreamStallTimeout = 10 * time.Second
	DefaultRevealAckTimeout   = 5 * time.Second
	DefaultVisibleTimeout     = 3 * time.Second
	DefaultStartupWaitTimeout = 5 * time.Second
)

// Frame represents one local IPC wire frame.
type Frame struct {
	Kind    FrameKind
	Channel uint32
	Body    []byte
}

func checkFrameHeader(kind FrameKind, length uint32) error {
	switch kind {
	case KindJSON:
		if length == 0 || length > MaxJSON {
			return protocol.ErrLimit
		}
	case KindBinary:
		if length == 0 || length > MaxBinary {
			return protocol.ErrLimit
		}
	case KindEnd:
		if length != 0 {
			return protocol.ErrStream
		}
	default:
		return protocol.ErrStream
	}
	return nil
}

// ReadFrame reads one local IPC frame, validating kind and length before allocating.
func ReadFrame(r io.Reader) (Frame, error) {
	var hdr [HeaderSize]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Frame{}, err
	}
	length := binary.BigEndian.Uint32(hdr[0:4])
	kind := FrameKind(hdr[4])
	channel := binary.BigEndian.Uint32(hdr[5:9])
	if err := checkFrameHeader(kind, length); err != nil {
		return Frame{}, err
	}
	var body []byte
	if length > 0 {
		body = make([]byte, length)
		if _, err := io.ReadFull(r, body); err != nil {
			clear(body)
			if err == io.EOF {
				return Frame{}, io.ErrUnexpectedEOF
			}
			return Frame{}, err
		}
	}
	if kind == KindJSON {
		if _, err := parseMessage(body); err != nil {
			clear(body)
			return Frame{}, err
		}
	}
	return Frame{Kind: kind, Channel: channel, Body: body}, nil
}

// WriteFrame validates and writes one local IPC frame.
func WriteFrame(w io.Writer, f Frame) error {
	if len(f.Body) > MaxJSON {
		return protocol.ErrLimit
	}
	n := uint32(len(f.Body))
	if err := checkFrameHeader(f.Kind, n); err != nil {
		return err
	}
	if f.Kind == KindJSON {
		if _, err := parseMessage(f.Body); err != nil {
			return err
		}
	}
	var hdr [HeaderSize]byte
	binary.BigEndian.PutUint32(hdr[0:4], n)
	hdr[4] = byte(f.Kind)
	binary.BigEndian.PutUint32(hdr[5:9], f.Channel)
	if err := writeAll(w, hdr[:]); err != nil {
		return err
	}
	return writeAll(w, f.Body)
}

func writeAll(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}
