package main

import (
	"io"
	"os"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"octact/core/ports"
)

var (
	newConsole    = kernel.NewProc("CreatePseudoConsole")
	resizeConsole = kernel.NewProc("ResizePseudoConsole")
	closeConsole  = kernel.NewProc("ClosePseudoConsole")
)
var _ ports.Terminals = executionHost{}

type conPTY struct {
	*jobProcess
	in, out *os.File
	mu      sync.Mutex
	console uintptr
	closed  chan struct{}
}

func coord(s ports.Size) uintptr { return uintptr(s.Cols) | uintptr(s.Rows)<<16 }

func (h executionHost) OpenTerminal(c ports.ManagedCommand, s ports.Size) (ports.Terminal, error) {
	if err := h.authorize(); err != nil {
		return nil, err
	}
	return startConsole(c, s, true)
}

func startConsole(c ports.ManagedCommand, s ports.Size, checkWrite bool) (*conPTY, error) {
	if newConsole.Find() != nil || resizeConsole.Find() != nil || closeConsole.Find() != nil {
		return nil, os.ErrInvalid
	}
	r, in, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	out, w, err := os.Pipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	defer w.Close()
	t := &conPTY{in: in, out: out, closed: make(chan struct{})}
	if hr, _, _ := newConsole.Call(coord(s), r.Fd(), w.Fd(), 0, uintptr(unsafe.Pointer(&t.console))); hr != 0 {
		in.Close()
		out.Close()
		return nil, os.ErrInvalid
	}
	t.jobProcess, err = startJob(c, t.console, checkWrite)
	if err != nil {
		in.Close()
		out.Close()
		closeConsole.Call(t.console)
		return nil, err
	}
	// ClosePseudoConsole may wait for the final output to be drained. Never
	// run it on the reader, or hold the resize lock during the call.
	go func() {
		<-t.Done()
		t.mu.Lock()
		h := t.console
		t.console = 0
		t.mu.Unlock()
		closeConsole.Call(h)
		close(t.closed)
	}()
	return t, nil
}

func (t *conPTY) Resize(s ports.Size) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.console == 0 {
		return os.ErrClosed
	}
	if hr, _, _ := resizeConsole.Call(t.console, coord(s)); hr != 0 {
		return os.ErrInvalid
	}
	return nil
}

func (t *conPTY) Read(p []byte) (int, error) {
	n, err := t.out.Read(p)
	if err == syscall.ERROR_BROKEN_PIPE {
		return n, io.EOF
	}
	return n, err
}

func (t *conPTY) Write(p []byte) (int, error) { return t.in.Write(p) }

func (t *conPTY) Close() error {
	err := t.in.Close()
	if e := t.out.Close(); err == nil {
		err = e
	}
	select {
	case <-t.closed:
		return err
	case <-time.After(5 * time.Second):
		return os.ErrDeadlineExceeded
	}
}
