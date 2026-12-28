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

var _ ports.PTYManager = platform{}

type conPTY struct {
	job     syscall.Handle
	process syscall.Handle
	pid     int
	in, out *os.File
	mu      sync.Mutex
	console uintptr
	done    chan struct{}
	closed  chan struct{}
	once    sync.Once
}

func coord(s ports.PTYSize) uintptr { return uintptr(s.Cols) | uintptr(s.Rows)<<16 }

func (platform) OpenPTY(req ports.PTYRequest) (ports.PTYSession, error) {
	if newConsole.Find() != nil || resizeConsole.Find() != nil || closeConsole.Find() != nil {
		return nil, os.ErrInvalid
	}
	var exePath, cmdLine string
	var err error
	if req.Command == "" && len(req.Argv) == 0 {
		exePath = defaultWinShell()
		cmdLine = syscall.EscapeArg(exePath)
	} else {
		exePath, cmdLine, err = buildWinCommand(req.Command, req.Argv)
		if err != nil {
			return nil, err
		}
	}
	dir, err := resolveCwd(req.Cwd)
	if err != nil {
		return nil, err
	}
	env := buildWinEnvBlock(nil)
	job, err := newKillOnCloseJob()
	if err != nil {
		return nil, err
	}

	r, in, err := os.Pipe()
	if err != nil {
		syscall.CloseHandle(syscall.Handle(job))
		return nil, err
	}
	defer r.Close()
	out, w, err := os.Pipe()
	if err != nil {
		in.Close()
		syscall.CloseHandle(syscall.Handle(job))
		return nil, err
	}
	defer w.Close()

	rows, cols := req.Rows, req.Cols
	if rows <= 0 {
		rows = 24
	}
	if cols <= 0 {
		cols = 80
	}
	t := &conPTY{
		job:    syscall.Handle(job),
		in:     in,
		out:    out,
		done:   make(chan struct{}),
		closed: make(chan struct{}),
	}
	if hr, _, _ := newConsole.Call(coord(ports.PTYSize{Rows: rows, Cols: cols}), r.Fd(), w.Fd(), 0, uintptr(unsafe.Pointer(&t.console))); hr != 0 {
		in.Close()
		out.Close()
		syscall.CloseHandle(syscall.Handle(job))
		return nil, os.ErrInvalid
	}
	pi, err := spawnWithJob(exePath, cmdLine, dir, env, nil, job, t.console)
	if err != nil {
		in.Close()
		out.Close()
		closeConsole.Call(t.console)
		syscall.CloseHandle(syscall.Handle(job))
		return nil, err
	}
	defer syscall.CloseHandle(pi.Thread)
	if n, _, e := resumeThread.Call(uintptr(pi.Thread)); uint32(n) == 0xffffffff {
		terminateJobTree(job)
		in.Close()
		out.Close()
		closeConsole.Call(t.console)
		syscall.CloseHandle(pi.Process)
		syscall.CloseHandle(syscall.Handle(job))
		return nil, e
	}
	t.process = pi.Process
	t.pid = int(pi.ProcessId)

	go func() {
		_, _ = syscall.WaitForSingleObject(t.process, syscall.INFINITE)
		close(t.done)
		t.mu.Lock()
		h := t.console
		t.console = 0
		t.mu.Unlock()
		if h != 0 {
			closeConsole.Call(h)
		}
		syscall.CloseHandle(t.process)
		syscall.CloseHandle(t.job)
		close(t.closed)
	}()
	return t, nil
}

func (t *conPTY) PID() int              { return t.pid }
func (t *conPTY) Done() <-chan struct{} { return t.done }

func (t *conPTY) Resize(s ports.PTYSize) error {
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
	var err error
	t.once.Do(func() {
		terminateJobTree(uintptr(t.job))
		err = t.in.Close()
		if e := t.out.Close(); err == nil {
			err = e
		}
		select {
		case <-t.closed:
		case <-time.After(2 * time.Second):
		}
	})
	return err
}
