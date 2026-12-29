package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"octact/core/ports"
)

var _ ports.Executor = platform{}

var (
	createJob      = kernel.NewProc("CreateJobObjectW")
	setJob         = kernel.NewProc("SetInformationJobObject")
	stopJob        = kernel.NewProc("TerminateJobObject")
	queryJob       = kernel.NewProc("QueryInformationJobObject")
	initAttributes = kernel.NewProc("InitializeProcThreadAttributeList")
	setAttribute   = kernel.NewProc("UpdateProcThreadAttribute")
	freeAttributes = kernel.NewProc("DeleteProcThreadAttributeList")
	resumeThread   = kernel.NewProc("ResumeThread")
)

func resolveWinExe(name, dir string) (string, error) {
	if name == "" {
		return "", errors.New("ERR_INVALID_PARAMS")
	}
	if strings.ContainsAny(name, `/\`) {
		cand := name
		if !filepath.IsAbs(cand) && dir != "" {
			cand = filepath.Join(dir, cand)
		}
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return filepath.Abs(cand)
		}
		if filepath.Ext(cand) == "" {
			if info, err := os.Stat(cand + ".exe"); err == nil && !info.IsDir() {
				return filepath.Abs(cand + ".exe")
			}
		}
		return "", errors.New("ERR_NOT_FOUND")
	}
	exts := []string{""}
	if filepath.Ext(name) == "" {
		exts = []string{".exe", ".cmd", ".bat", ".com"}
	}
	for _, pdir := range filepath.SplitList(os.Getenv("PATH")) {
		if pdir == "" {
			continue
		}
		if pdir == "." && dir != "" {
			pdir = dir
		}
		for _, ext := range exts {
			cand := filepath.Join(pdir, name+ext)
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				return filepath.Abs(cand)
			}
		}
	}
	return "", errors.New("ERR_NOT_FOUND")
}

func defaultWinShell() string {
	if comspec := os.Getenv("ComSpec"); comspec != "" {
		if info, err := os.Stat(comspec); err == nil && !info.IsDir() {
			return comspec
		}
	}
	if sysRoot := os.Getenv("SystemRoot"); sysRoot != "" {
		return filepath.Join(sysRoot, "System32", "cmd.exe")
	}
	return `C:\Windows\System32\cmd.exe`
}

func buildWinCommand(command string, argv []string, dir string) (exePath string, cmdLine string, err error) {
	if command != "" {
		shell := defaultWinShell()
		return shell, syscall.EscapeArg(shell) + ` /d /s /c "` + command + `"`, nil
	}
	if len(argv) == 0 {
		return "", "", errors.New("ERR_INVALID_PARAMS")
	}
	exePath, err = resolveWinExe(argv[0], dir)
	if err != nil {
		return "", "", err
	}
	parts := make([]string, len(argv))
	parts[0] = syscall.EscapeArg(exePath)
	for i := 1; i < len(argv); i++ {
		parts[i] = syscall.EscapeArg(argv[i])
	}
	return exePath, strings.Join(parts, " "), nil
}

func buildWinEnvBlock(extra map[string]string) []uint16 {
	merged := make(map[string]string)
	keys := make(map[string]string)
	for _, pair := range os.Environ() {
		k, v, ok := strings.Cut(pair, "=")
		if !ok || k == "" {
			continue
		}
		upper := strings.ToUpper(k)
		keys[upper] = k
		merged[upper] = v
	}
	for k, v := range extra {
		upper := strings.ToUpper(k)
		keys[upper] = k
		merged[upper] = v
	}
	var pairs []string
	for upper, v := range merged {
		pairs = append(pairs, keys[upper]+"="+v)
	}
	return utf16.Encode([]rune(strings.Join(pairs, "\x00") + "\x00\x00"))
}

func resolveCwd(cwd string) (string, error) {
	if cwd == "" {
		return os.Getwd()
	}
	info, err := os.Stat(cwd)
	if err != nil || !info.IsDir() {
		return "", errors.New("ERR_INVALID_PATH")
	}
	return filepath.Abs(cwd)
}

type cappedWriter struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.limit <= 0 {
		w.buf.Write(p)
		return len(p), nil
	}
	remain := w.limit - w.buf.Len()
	if remain > 0 {
		if len(p) <= remain {
			w.buf.Write(p)
		} else {
			w.buf.Write(p[:remain])
			w.truncated = true
		}
	} else if len(p) > 0 {
		w.truncated = true
	}
	return len(p), nil
}

func newKillOnCloseJob() (uintptr, error) {
	job, _, err := createJob.Call(0, 0)
	if job == 0 {
		return 0, err
	}
	var limits [18]uint64
	limits[2] = 0x2000 // JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if ok, _, err := setJob.Call(job, 9, uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits)); ok == 0 {
		syscall.CloseHandle(syscall.Handle(job))
		return 0, err
	}
	return job, nil
}

func spawnWithJob(exePath, cmdLine, dir string, env []uint16, files []*os.File, job uintptr, console uintptr, visible bool) (syscall.ProcessInformation, error) {
	var pi syscall.ProcessInformation
	appPtr, err := syscall.UTF16PtrFromString(exePath)
	if err != nil {
		return pi, err
	}
	linePtr, err := syscall.UTF16PtrFromString(cmdLine)
	if err != nil {
		return pi, err
	}
	dirPtr, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return pi, err
	}
	current, err := syscall.GetCurrentProcess()
	if err != nil {
		return pi, err
	}
	var inherited [3]syscall.Handle
	hasHandles := len(files) == 3
	if hasHandles {
		for i, f := range files {
			if err = syscall.DuplicateHandle(current, syscall.Handle(f.Fd()), current, &inherited[i], 0, true, syscall.DUPLICATE_SAME_ACCESS); err != nil {
				for j := 0; j < i; j++ {
					syscall.CloseHandle(inherited[j])
				}
				return pi, err
			}
			defer syscall.CloseHandle(inherited[i])
		}
	}

	count := uintptr(1)
	if hasHandles {
		count++
	}
	if console != 0 {
		count++
	}
	var size uintptr
	initAttributes.Call(0, count, 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 || size > 65536 {
		return pi, os.ErrInvalid
	}
	buf := make([]byte, size)
	var pin runtime.Pinner
	pin.Pin(&buf[0])
	defer pin.Unpin()
	list := uintptr(unsafe.Pointer(&buf[0]))
	if ok, _, e := initAttributes.Call(list, count, 0, uintptr(unsafe.Pointer(&size))); ok == 0 {
		return pi, e
	}
	defer freeAttributes.Call(list)

	jobs := []uintptr{job}
	pin.Pin(&jobs[0])
	if ok, _, e := setAttribute.Call(list, 0, 0x2000d, uintptr(unsafe.Pointer(&jobs[0])), unsafe.Sizeof(job), 0, 0); ok == 0 {
		return pi, e
	}
	if hasHandles {
		pin.Pin(&inherited[0])
		if ok, _, e := setAttribute.Call(list, 0, 0x20002, uintptr(unsafe.Pointer(&inherited[0])), unsafe.Sizeof(inherited), 0, 0); ok == 0 {
			return pi, e
		}
	}
	if console != 0 {
		if ok, _, e := setAttribute.Call(list, 0, 0x20016, console, unsafe.Sizeof(console), 0, 0); ok == 0 {
			return pi, e
		}
	}

	si := struct {
		syscall.StartupInfo
		List *byte
	}{List: &buf[0]}
	si.Cb = uint32(unsafe.Sizeof(si))
	if hasHandles {
		si.Flags = syscall.STARTF_USESTDHANDLES | syscall.STARTF_USESHOWWINDOW
		// Only an explicit GUI launch may override the default SW_HIDE.
		// Keep CREATE_NO_WINDOW for console applications.
		if visible {
			si.ShowWindow = syscall.SW_SHOWNOACTIVATE
		}
		si.StdInput, si.StdOutput, si.StdErr = inherited[0], inherited[1], inherited[2]
	} else {
		si.Flags = syscall.STARTF_USESTDHANDLES
		if console == 0 {
			si.Flags |= syscall.STARTF_USESHOWWINDOW
		}
	}
	createFlags := uint32(syscall.CREATE_UNICODE_ENVIRONMENT | 0x80000 | 4) // extended, unicode, suspended
	if console == 0 {
		createFlags |= 0x08000000 // CREATE_NO_WINDOW
	}
	err = syscall.CreateProcess(appPtr, linePtr, nil, nil, hasHandles, createFlags, &env[0], dirPtr, &si.StartupInfo, &pi)
	runtime.KeepAlive(env)
	runtime.KeepAlive(inherited)
	runtime.KeepAlive(jobs)
	return pi, err
}

func terminateJobTree(job uintptr) {
	stopJob.Call(job, 1)
	until := time.Now().Add(2 * time.Second)
	var info struct {
		Times                             [4]int64
		Faults, Total, Active, Terminated uint32
	}
	for time.Now().Before(until) {
		if ok, _, _ := queryJob.Call(job, 1, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), 0); ok == 0 || info.Active == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (platform) Exec(ctx context.Context, req ports.ExecRequest) (ports.ExecResult, error) {
	var out ports.ExecResult
	dir, err := resolveCwd(req.Cwd)
	if err != nil {
		return out, err
	}
	exePath, cmdLine, err := buildWinCommand(req.Command, req.Argv, dir)
	if err != nil {
		return out, err
	}
	env := buildWinEnvBlock(req.Env)
	job, err := newKillOnCloseJob()
	if err != nil {
		return out, err
	}
	defer syscall.CloseHandle(syscall.Handle(job))

	devNull, err := os.Open(os.DevNull)
	if err != nil {
		return out, err
	}
	defer devNull.Close()
	outR, outW, err := os.Pipe()
	if err != nil {
		return out, err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		outR.Close()
		outW.Close()
		return out, err
	}

	pi, err := spawnWithJob(exePath, cmdLine, dir, env, []*os.File{devNull, outW, errW}, job, 0, false)
	outW.Close()
	errW.Close()
	if err != nil {
		outR.Close()
		errR.Close()
		return out, err
	}
	defer syscall.CloseHandle(pi.Process)
	defer syscall.CloseHandle(pi.Thread)

	maxOut := req.MaxOut
	if maxOut <= 0 {
		maxOut = 512 << 10
	}
	stdoutBuf := &cappedWriter{limit: maxOut}
	stderrBuf := &cappedWriter{limit: maxOut}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer outR.Close()
		_, _ = io.Copy(stdoutBuf, outR)
	}()
	go func() {
		defer wg.Done()
		defer errR.Close()
		_, _ = io.Copy(stderrBuf, errR)
	}()

	if n, _, e := resumeThread.Call(uintptr(pi.Thread)); uint32(n) == 0xffffffff {
		terminateJobTree(job)
		outR.Close()
		errR.Close()
		wg.Wait()
		return out, e
	}

	waitDone := make(chan struct{})
	go func() {
		_, _ = syscall.WaitForSingleObject(pi.Process, syscall.INFINITE)
		close(waitDone)
	}()

	select {
	case <-waitDone:
	case <-ctx.Done():
		out.TimedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
		terminateJobTree(job)
		<-waitDone
	}
	// Always reap any lingering descendants spawned by the command.
	terminateJobTree(job)

	drainTimer := time.AfterFunc(2*time.Second, func() {
		outR.Close()
		errR.Close()
	})
	wg.Wait()
	drainTimer.Stop()

	var code uint32
	_ = syscall.GetExitCodeProcess(pi.Process, &code)
	out.ExitCode = int(code)
	out.Stdout = stdoutBuf.buf.Bytes()
	out.Stderr = stderrBuf.buf.Bytes()
	out.Truncated = stdoutBuf.truncated || stderrBuf.truncated
	return out, nil
}
