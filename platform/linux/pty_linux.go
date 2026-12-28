package main

import (
	"errors"
	"io"
	"os"
	"strconv"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

var _ ports.PTYManager = platform{}

type unixPTY struct {
	leader *os.Process
	pid    int
	master *os.File
	done   chan struct{}
	mu     sync.Mutex
	reaped bool
	once   sync.Once
}

func (t *unixPTY) PID() int              { return t.pid }
func (t *unixPTY) Done() <-chan struct{} { return t.done }

func (t *unixPTY) Resize(s ports.PTYSize) error {
	raw, err := t.master.SyscallConn()
	if err != nil {
		return err
	}
	var resize error
	err = raw.Control(func(fd uintptr) {
		resize = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(s.Rows), Col: uint16(s.Cols)})
	})
	return errors.Join(err, resize)
}

func (t *unixPTY) Read(data []byte) (int, error) {
	n, err := t.master.Read(data)
	if errors.Is(err, unix.EIO) {
		return n, io.EOF
	}
	return n, err
}

func (t *unixPTY) Write(data []byte) (int, error) { return t.master.Write(data) }

func (t *unixPTY) Close() error {
	var err error
	t.once.Do(func() {
		t.mu.Lock()
		if !t.reaped {
			_ = unix.Kill(-t.pid, unix.SIGKILL)
		}
		t.mu.Unlock()
		err = t.master.Close()
		<-t.done
	})
	return err
}

func slaveName(fd int) (string, error) {
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		return "", err
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		return "", err
	}
	return "/dev/pts/" + strconv.Itoa(n), nil
}

func (platform) OpenPTY(req ports.PTYRequest) (ports.PTYSession, error) {
	dir, err := resolveUnixCwd(req.Cwd)
	if err != nil {
		return nil, err
	}
	var exePath string
	var args []string
	if req.Command == "" && len(req.Argv) == 0 {
		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/sh"
		}
		exePath = shell
		args = []string{shell}
	} else {
		exePath, args, err = buildUnixCommand(req.Command, req.Argv, dir)
		if err != nil {
			return nil, err
		}
	}
	const flags = unix.O_RDWR | unix.O_NOCTTY | unix.O_CLOEXEC
	fd, err := unix.Open("/dev/ptmx", flags|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	master := os.NewFile(uintptr(fd), "ptmx")
	name, err := slaveName(fd)
	if err != nil {
		master.Close()
		return nil, err
	}
	slave, err := os.OpenFile(name, flags|unix.O_NOFOLLOW, 0)
	if err != nil {
		master.Close()
		return nil, err
	}
	defer slave.Close()

	rows, cols := req.Rows, req.Cols
	if rows <= 0 {
		rows = 24
	}
	if cols <= 0 {
		cols = 80
	}
	t := &unixPTY{master: master, done: make(chan struct{})}
	if err = t.Resize(ports.PTYSize{Rows: rows, Cols: cols}); err != nil {
		master.Close()
		return nil, err
	}
	env := buildUnixEnv(map[string]string{"TERM": "xterm-256color"})
	proc, err := os.StartProcess(exePath, args, &os.ProcAttr{
		Dir:   dir,
		Env:   env,
		Files: []*os.File{slave, slave, slave},
		Sys:   &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0},
	})
	if err != nil {
		master.Close()
		return nil, err
	}
	t.leader = proc
	t.pid = proc.Pid
	go func() {
		defer close(t.done)
		_ = waitLeaderNoReap(t.pid)
		t.mu.Lock()
		if !t.reaped {
			_ = unix.Kill(-t.pid, unix.SIGKILL)
			_, _ = proc.Wait()
			t.reaped = true
		}
		t.mu.Unlock()
	}()
	return t, nil
}
