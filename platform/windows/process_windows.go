package main

import (
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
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
	job      syscall.Handle
	process  syscall.Handle
	pid      int
	done     chan struct{}
	exited   atomic.Bool
	exitCode atomic.Int32
	ring     *ringBuffer
	stopOnce sync.Once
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
	p.stopOnce.Do(func() {
		terminateJobTree(uintptr(p.job))
		<-p.done
	})
	return nil
}

func (platform) StartProcess(req ports.ProcessRequest) (ports.ManagedProcess, error) {
	exePath, cmdLine, err := buildWinCommand(req.Command, req.Argv)
	if err != nil {
		return nil, err
	}
	dir, err := resolveCwd(req.Cwd)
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

	pi, err := spawnWithJob(exePath, cmdLine, dir, env, []*os.File{devNull, w, w}, job, 0)
	w.Close()
	if err != nil {
		r.Close()
		syscall.CloseHandle(syscall.Handle(job))
		return nil, err
	}
	defer syscall.CloseHandle(pi.Thread)

	if n, _, e := resumeThread.Call(uintptr(pi.Thread)); uint32(n) == 0xffffffff {
		terminateJobTree(job)
		r.Close()
		syscall.CloseHandle(pi.Process)
		syscall.CloseHandle(syscall.Handle(job))
		return nil, e
	}

	mp := &winManagedProcess{
		job:     syscall.Handle(job),
		process: pi.Process,
		pid:     int(pi.ProcessId),
		done:    make(chan struct{}),
		ring:    &ringBuffer{max: 64 << 10},
	}
	go func() {
		defer r.Close()
		_, _ = io.Copy(mp.ring, r)
	}()
	go func() {
		_, _ = syscall.WaitForSingleObject(mp.process, syscall.INFINITE)
		var code uint32
		_ = syscall.GetExitCodeProcess(mp.process, &code)
		mp.exitCode.Store(int32(code))
		mp.exited.Store(true)
		close(mp.done)
		syscall.CloseHandle(mp.process)
		syscall.CloseHandle(mp.job)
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
