package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

var _ ports.Executor = platform{}

func lookPathUnix(name, dir string) (string, error) {
	if name == "" {
		return "", errors.New("ERR_INVALID_PARAMS")
	}
	if strings.Contains(name, "/") {
		cand := name
		if !filepath.IsAbs(cand) && dir != "" {
			cand = filepath.Join(dir, cand)
		}
		st, err := os.Stat(cand)
		if err == nil && !st.IsDir() && st.Mode()&0111 != 0 {
			return filepath.Abs(cand)
		}
		return "", errors.New("ERR_NOT_FOUND")
	}
	pathEnv := os.Getenv("PATH")
	if pathEnv == "" {
		pathEnv = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	for _, pdir := range filepath.SplitList(pathEnv) {
		if pdir == "" || pdir == "." {
			if dir != "" {
				pdir = dir
			} else {
				pdir = "."
			}
		}
		cand := filepath.Join(pdir, name)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() && st.Mode()&0111 != 0 {
			return filepath.Abs(cand)
		}
	}
	return "", errors.New("ERR_NOT_FOUND")
}

func buildUnixCommand(command string, argv []string, dir string) (exePath string, args []string, err error) {
	if command != "" {
		return "/bin/sh", []string{"/bin/sh", "-c", command}, nil
	}
	if len(argv) == 0 {
		return "", nil, errors.New("ERR_INVALID_PARAMS")
	}
	exePath, err = lookPathUnix(argv[0], dir)
	if err != nil {
		return "", nil, err
	}
	args = append([]string{exePath}, argv[1:]...)
	return exePath, args, nil
}

func buildUnixEnv(extra map[string]string) []string {
	merged := make(map[string]string)
	for _, pair := range os.Environ() {
		k, v, ok := strings.Cut(pair, "=")
		if ok && k != "" {
			merged[k] = v
		}
	}
	if _, ok := merged["LANG"]; !ok {
		merged["LANG"] = "C.UTF-8"
	}
	for k, v := range extra {
		merged[k] = v
	}
	out := make([]string, 0, len(merged))
	for k, v := range merged {
		out = append(out, k+"="+v)
	}
	return out
}

func resolveUnixCwd(cwd string) (string, error) {
	if cwd == "" {
		return os.Getwd()
	}
	st, err := os.Stat(cwd)
	if err != nil || !st.IsDir() {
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

func (platform) Exec(ctx context.Context, req ports.ExecRequest) (ports.ExecResult, error) {
	var out ports.ExecResult
	dir, err := resolveUnixCwd(req.Cwd)
	if err != nil {
		return out, err
	}
	exePath, args, err := buildUnixCommand(req.Command, req.Argv, dir)
	if err != nil {
		return out, err
	}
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

	proc, err := os.StartProcess(exePath, args, &os.ProcAttr{
		Dir:   dir,
		Env:   buildUnixEnv(req.Env),
		Files: []*os.File{devNull, outW, errW},
		Sys:   &syscall.SysProcAttr{Setpgid: true},
	})
	outW.Close()
	errW.Close()
	if err != nil {
		outR.Close()
		errR.Close()
		return out, err
	}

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

	err = observeLeader(ctx, proc.Pid)
	if errors.Is(err, context.DeadlineExceeded) {
		out.TimedOut = true
	}
	// Always terminate the entire process group before releasing leader PID.
	_ = unix.Kill(-proc.Pid, unix.SIGKILL)
	state, waitErr := proc.Wait()

	drainTimer := time.AfterFunc(2*time.Second, func() {
		outR.Close()
		errR.Close()
	})
	wg.Wait()
	drainTimer.Stop()

	if waitErr == nil && state != nil {
		out.ExitCode = state.ExitCode()
	} else {
		out.ExitCode = -1
	}
	out.Stdout = stdoutBuf.buf.Bytes()
	out.Stderr = stderrBuf.buf.Bytes()
	out.Truncated = stdoutBuf.truncated || stderrBuf.truncated
	return out, nil
}

func observeLeader(ctx context.Context, pid int) error {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		var info unix.Siginfo
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOHANG|unix.WNOWAIT, nil)
		if err != nil && err != unix.EINTR {
			return err
		}
		if info.Signo != 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}
