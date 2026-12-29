package main

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

var _ ports.ProcessManager = platform{}

type ringBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (r *ringBuffer) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = append(r.buf, p...)
	if len(r.buf) > r.max {
		r.buf = append([]byte(nil), r.buf[len(r.buf)-r.max:]...)
	}
	return len(p), nil
}

func (r *ringBuffer) Bytes() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]byte, len(r.buf))
	copy(out, r.buf)
	return out
}

func waitLeaderNoReap(pid int) error {
	for {
		var info unix.Siginfo
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if err == unix.EINTR {
			continue
		}
		return err
	}
}

type unixManagedProcess struct {
	pid        int
	done       chan struct{}
	ring       *ringBuffer
	mu         sync.Mutex
	exited     bool
	reaped     bool
	exitCode   int
	waitNoReap func() error
	killGroup  func(sig syscall.Signal) error
	waitReap   func() (int, error)
	waitIO     func()
	grace      time.Duration
}

func newUnixManagedProcess(
	pid int,
	ring *ringBuffer,
	waitNoReap func() error,
	killGroup func(syscall.Signal) error,
	waitReap func() (int, error),
	waitIO func(),
) *unixManagedProcess {
	if ring == nil {
		ring = &ringBuffer{max: 64 << 10}
	}
	mp := &unixManagedProcess{
		pid:        pid,
		done:       make(chan struct{}),
		ring:       ring,
		waitNoReap: waitNoReap,
		killGroup:  killGroup,
		waitReap:   waitReap,
		waitIO:     waitIO,
		grace:      300 * time.Millisecond,
	}
	go mp.monitor()
	return mp
}

func (p *unixManagedProcess) monitor() {
	defer close(p.done)
	if p.waitNoReap != nil {
		_ = p.waitNoReap()
	}
	p.mu.Lock()
	if !p.reaped {
		// Leader is still unreaped, so its PID/PGID cannot be reused while we clean up descendants.
		if p.killGroup != nil {
			_ = p.killGroup(unix.SIGKILL)
		}
		if p.waitReap != nil {
			if code, err := p.waitReap(); err == nil {
				p.exitCode = code
			}
		}
		p.reaped = true
	}
	p.mu.Unlock()
	// Drain stdout/stderr pipe completely before marking exited and closing Done.
	if p.waitIO != nil {
		p.waitIO()
	}
	p.mu.Lock()
	p.exited = true
	p.mu.Unlock()
}

func (p *unixManagedProcess) PID() int { return p.pid }

func (p *unixManagedProcess) Running() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.exited
}

func (p *unixManagedProcess) ExitCode() (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.exited {
		return 0, false
	}
	return p.exitCode, true
}

func (p *unixManagedProcess) Output() []byte        { return p.ring.Bytes() }
func (p *unixManagedProcess) Done() <-chan struct{} { return p.done }

func (p *unixManagedProcess) Kill(force bool) error {
	p.mu.Lock()
	if p.reaped || p.exited {
		p.mu.Unlock()
		<-p.done
		return nil
	}
	if force {
		if p.killGroup != nil {
			_ = p.killGroup(unix.SIGKILL)
		}
		p.mu.Unlock()
		<-p.done
		return nil
	}
	if p.killGroup != nil {
		_ = p.killGroup(unix.SIGTERM)
	}
	grace := p.grace
	p.mu.Unlock()

	if grace <= 0 {
		grace = 300 * time.Millisecond
	}
	select {
	case <-p.done:
		return nil
	case <-time.After(grace):
	}

	p.mu.Lock()
	if !p.reaped && !p.exited && p.killGroup != nil {
		_ = p.killGroup(unix.SIGKILL)
	}
	p.mu.Unlock()
	<-p.done
	return nil
}

func (platform) StartProcess(req ports.ProcessRequest) (ports.ManagedProcess, error) {
	if req.Visible || req.Foreground {
		return nil, ports.GUIError("ERR_UNAVAILABLE")
	}
	dir, err := resolveUnixCwd(req.Cwd)
	if err != nil {
		return nil, err
	}
	exePath, args, err := buildUnixCommand(req.Command, req.Argv, dir)
	if err != nil {
		return nil, err
	}
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		return nil, err
	}
	defer devNull.Close()
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	proc, err := os.StartProcess(exePath, args, &os.ProcAttr{
		Dir:   dir,
		Env:   buildUnixEnv(req.Env),
		Files: []*os.File{devNull, w, w},
		Sys:   &syscall.SysProcAttr{Setpgid: true},
	})
	w.Close()
	if err != nil {
		r.Close()
		return nil, err
	}
	ring := &ringBuffer{max: 64 << 10}
	var ioWg sync.WaitGroup
	ioWg.Add(1)
	go func() {
		defer ioWg.Done()
		defer r.Close()
		_, _ = io.Copy(ring, r)
	}()
	pid := proc.Pid
	mp := newUnixManagedProcess(
		pid,
		ring,
		func() error { return waitLeaderNoReap(pid) },
		func(sig syscall.Signal) error { return unix.Kill(-pid, sig) },
		func() (int, error) {
			state, err := proc.Wait()
			if err != nil || state == nil {
				return -1, err
			}
			return state.ExitCode(), nil
		},
		func() {
			drainTimer := time.AfterFunc(2*time.Second, func() {
				_ = r.Close()
			})
			ioWg.Wait()
			drainTimer.Stop()
		},
	)
	return mp, nil
}

func (platform) ListOSProcesses(filter string) ([]ports.OSProcess, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(filter)
	out := []ports.OSProcess{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "comm"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(raw))
		if needle != "" && !strings.Contains(strings.ToLower(name), needle) {
			continue
		}
		out = append(out, ports.OSProcess{PID: pid, Name: name})
	}
	return out, nil
}

func (platform) KillOSProcess(pid int, force bool) error {
	sig := unix.SIGTERM
	if force {
		sig = unix.SIGKILL
	}
	return unix.Kill(pid, sig)
}
