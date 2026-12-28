package main

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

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

type unixManagedProcess struct {
	leader   *os.Process
	pid      int
	done     chan struct{}
	exited   atomic.Bool
	exitCode atomic.Int32
	ring     *ringBuffer
	stopOnce sync.Once
}

func (p *unixManagedProcess) PID() int      { return p.pid }
func (p *unixManagedProcess) Running() bool { return !p.exited.Load() }
func (p *unixManagedProcess) ExitCode() (int, bool) {
	if !p.exited.Load() {
		return 0, false
	}
	return int(p.exitCode.Load()), true
}
func (p *unixManagedProcess) Output() []byte        { return p.ring.Bytes() }
func (p *unixManagedProcess) Done() <-chan struct{} { return p.done }

func (p *unixManagedProcess) Kill(force bool) error {
	sig := unix.SIGTERM
	if force {
		sig = unix.SIGKILL
	}
	p.stopOnce.Do(func() {
		_ = unix.Kill(-p.pid, sig)
		if !force {
			_ = unix.Kill(-p.pid, unix.SIGKILL)
		}
		<-p.done
	})
	return nil
}

func (platform) StartProcess(req ports.ProcessRequest) (ports.ManagedProcess, error) {
	exePath, args, err := buildUnixCommand(req.Command, req.Argv)
	if err != nil {
		return nil, err
	}
	dir, err := resolveUnixCwd(req.Cwd)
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
	mp := &unixManagedProcess{
		leader: proc,
		pid:    proc.Pid,
		done:   make(chan struct{}),
		ring:   &ringBuffer{max: 64 << 10},
	}
	go func() {
		defer r.Close()
		_, _ = io.Copy(mp.ring, r)
	}()
	go func() {
		state, _ := proc.Wait()
		_ = unix.Kill(-mp.pid, unix.SIGKILL)
		if state != nil {
			mp.exitCode.Store(int32(state.ExitCode()))
		}
		mp.exited.Store(true)
		close(mp.done)
	}()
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
