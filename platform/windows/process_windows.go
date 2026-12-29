package main

import (
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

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

type winManagedProcess struct {
	mu       sync.Mutex
	job      syscall.Handle
	process  syscall.Handle
	pid      int
	done     chan struct{}
	exited   atomic.Bool
	exitCode atomic.Int32
	ring     *ringBuffer
	closed   bool
}

func (p *winManagedProcess) PID() int { return p.pid }

func (p *winManagedProcess) Running() bool { return !p.exited.Load() }

func (p *winManagedProcess) ExitCode() (int, bool) {
	if !p.exited.Load() {
		return 0, false
	}
	return int(p.exitCode.Load()), true
}

func (p *winManagedProcess) Output() []byte { return p.ring.Bytes() }

func (p *winManagedProcess) Done() <-chan struct{} { return p.done }

func (p *winManagedProcess) Kill(_ bool) error {
	p.mu.Lock()
	if p.closed || p.job == 0 || p.exited.Load() {
		p.mu.Unlock()
		<-p.done
		return nil
	}
	job := p.job
	terminateJobTree(uintptr(job))
	p.mu.Unlock()
	<-p.done
	return nil
}

func processShowMode(req ports.ProcessRequest) (uint16, error) {
	if req.Foreground {
		if !req.Visible || req.Command != "" || len(req.Argv) == 0 || req.Argv[0] == "" {
			return 0, ports.GUIError("ERR_INVALID_PARAMS")
		}
		return syscall.SW_SHOWNORMAL, nil
	}
	if req.Visible {
		return syscall.SW_SHOWNOACTIVATE, nil
	}
	return syscall.SW_HIDE, nil
}

func (platform) StartProcess(req ports.ProcessRequest) (ports.ManagedProcess, error) {
	show, err := processShowMode(req)
	if err != nil {
		return nil, err
	}
	var before uintptr
	if req.Foreground {
		before = win("GetForegroundWindow")
		if code := foregroundReady(before); code != "" {
			return nil, code
		}
	}
	dir, err := resolveCwd(req.Cwd)
	if err != nil {
		return nil, err
	}
	exePath, cmdLine, err := buildWinCommand(req.Command, req.Argv, dir)
	if err != nil {
		return nil, err
	}
	env := buildWinEnvBlock(req.Env)
	job, err := newKillOnCloseJob()
	if err != nil {
		return nil, err
	}

	devNull, err := os.Open(os.DevNull)
	if err != nil {
		syscall.CloseHandle(syscall.Handle(job))
		return nil, err
	}
	defer devNull.Close()
	r, w, err := os.Pipe()
	if err != nil {
		syscall.CloseHandle(syscall.Handle(job))
		return nil, err
	}

	pi, err := spawnWithJob(exePath, cmdLine, dir, env, []*os.File{devNull, w, w}, job, 0, show)
	w.Close()
	if err != nil {
		r.Close()
		syscall.CloseHandle(syscall.Handle(job))
		if req.Visible && (os.IsPermission(err) || err == syscall.Errno(740)) { // ERROR_ELEVATION_REQUIRED
			return nil, deniedGUI
		}
		return nil, err
	}
	defer syscall.CloseHandle(pi.Thread)

	// The new process is still suspended. Never resume into a changed desktop.
	if req.Foreground {
		if code := foregroundReady(before); code != "" {
			err = code
		}
	}
	if err == nil {
		if n, _, e := resumeThread.Call(uintptr(pi.Thread)); uint32(n) == 0xffffffff {
			err = e
		}
	}
	if err != nil {
		terminateJobTree(job)
		r.Close()
		syscall.CloseHandle(pi.Process)
		syscall.CloseHandle(syscall.Handle(job))
		return nil, err
	}

	mp := &winManagedProcess{
		job:     syscall.Handle(job),
		process: pi.Process,
		pid:     int(pi.ProcessId),
		done:    make(chan struct{}),
		ring:    &ringBuffer{max: 64 << 10},
	}
	var ioWg sync.WaitGroup
	ioWg.Add(1)
	go func() {
		defer ioWg.Done()
		defer r.Close()
		_, _ = io.Copy(mp.ring, r)
	}()
	go func() {
		_, _ = syscall.WaitForSingleObject(mp.process, syscall.INFINITE)
		var code uint32
		_ = syscall.GetExitCodeProcess(mp.process, &code)
		mp.mu.Lock()
		mp.exitCode.Store(int32(code))
		mp.closed = true
		procHandle := mp.process
		jobHandle := mp.job
		mp.process = 0
		mp.job = 0
		mp.mu.Unlock()
		if jobHandle != 0 {
			terminateJobTree(uintptr(jobHandle))
		}
		// Drain stdout/stderr pipe completely before closing Done so callers
		// reading Output immediately after <-Done never observe truncated output.
		drainTimer := time.AfterFunc(2*time.Second, func() {
			_ = r.Close()
		})
		ioWg.Wait()
		drainTimer.Stop()
		if procHandle != 0 {
			syscall.CloseHandle(procHandle)
		}
		if jobHandle != 0 {
			syscall.CloseHandle(jobHandle)
		}
		mp.exited.Store(true)
		close(mp.done)
	}()
	return mp, nil
}

func (platform) ListOSProcesses(filter string) ([]ports.OSProcess, error) {
	h, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(h)
	var item syscall.ProcessEntry32
	item.Size = uint32(unsafe.Sizeof(item))
	needle := strings.ToLower(filter)
	out := []ports.OSProcess{}
	for err = syscall.Process32First(h, &item); err == nil; err = syscall.Process32Next(h, &item) {
		name := syscall.UTF16ToString(item.ExeFile[:])
		if needle != "" && !strings.Contains(strings.ToLower(name), needle) {
			continue
		}
		out = append(out, ports.OSProcess{PID: int(item.ProcessID), Name: name})
	}
	if err != syscall.ERROR_NO_MORE_FILES {
		return out, err
	}
	return out, nil
}

func (platform) KillOSProcess(pid int, _ bool) error {
	h, err := syscall.OpenProcess(syscall.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	return syscall.TerminateProcess(h, 1)
}
