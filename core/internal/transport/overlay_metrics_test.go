package transport

import (
	"bytes"
	"io"
	p "octact/core/internal/protocol"
	"testing"
)

type counted struct {
	bytes.Buffer
	calls int
}

func (w *counted) Write(b []byte) (int, error) { w.calls++; return w.Buffer.Write(b) }

type shortFrame struct{}

func (shortFrame) Write(b []byte) (int, error) { return len(b) - 1, nil }
func TestOverlayFrame(t *testing.T) {
	l := &link{tcp: &overlayConn{}}
	w := &counted{}
	body := []byte("control")
	if err := l.writeControl(w, body); err != nil || w.calls != 1 {
		t.Fatal(err, w.calls)
	}
	got, e := p.ReadControl(w)
	if e != nil || !bytes.Equal(got, body) {
		t.Fatal("framing")
	}
	if l.writeControl(shortFrame{}, body) != io.ErrShortWrite {
		t.Fatal("partial frame accepted")
	}
	w.Reset()
	w.calls = 0
	l.tcp = nil
	if err := l.writeControl(w, body); err != nil || w.calls != 2 {
		t.Fatal("unexpected non-overlay change")
	}
}
