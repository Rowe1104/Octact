package main

import (
	"context"
	"errors"
	"os"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

var _ ports.Executor = platform{}

// Only the separately provisioned execution helper can implement this
// port. The runtime must verify its account and ACLs at admission.
func (platform) Execute(ctx context.Context, c ports.Command) (int64, error) {
	// The execution helper must inherit NoNewPrivileges from its supervisor.
	// This also blocks privilege gain through file capabilities.
	restricted, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
	if err != nil || restricted != 1 || os.Geteuid() == 0 || os.Getuid() != os.Geteuid() {
		return 0, ports.ErrIsolation
	}
	pins, err := c.Pin(platform{})
	if err != nil {
		return 0, err
	}
	defer pins.Close()
	image := pins.Program.(*handle)
	var st unix.Stat_t
	if unix.Fstat(int(image.Fd()), &st) != nil || st.Mode&0111 == 0 || st.Mode&06000 != 0 || int(st.Uid) == os.Geteuid() {
		return 0, ports.ErrProgram
	}
	// CLOEXEC descriptors remain live through chdir and execve lookup.
	fdName := func(h ports.Handle) string { return "/proc/self/fd/" + strconv.Itoa(int(h.(*handle).Fd())) }
	path, dir := fdName(image), fdName(pins.Directory)
	if e := unix.Access(path, unix.W_OK); e != unix.EACCES && e != unix.EROFS {
		return 0, ports.ErrProgram
	}
	return c.Capture(ctx, func(files []*os.File) (int64, error) {
		if err := c.BeforeStart(); err != nil {
			return 0, err
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		proc, err := os.StartProcess(path, c.Argv, &os.ProcAttr{Dir: dir, Env: c.Env, Files: files, Sys: &syscall.SysProcAttr{Setpgid: true}})
		if err != nil {
			return 0, err
		}
		// Observe exit without reaping. Keep the leader PID reserved until
		// the whole managed group has been signalled, including on success.
		err = observe(ctx, proc.Pid)
		if e := unix.Kill(-proc.Pid, unix.SIGKILL); e != nil && e != unix.ESRCH {
			err = errors.Join(err, e, proc.Kill())
		}
		state, e := proc.Wait()
		// A successful signal alone does not prove cleanup. Probe only,
		// never signal a numeric group again after releasing the leader PID.
		until := time.Now().Add(2 * time.Second)
		for {
			probe := unix.Kill(-proc.Pid, 0)
			if probe == unix.ESRCH {
				break
			}
			if probe != nil || time.Now().After(until) {
				return 0, errors.Join(err, e, probe, os.ErrDeadlineExceeded)
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err != nil || e != nil {
			return 0, errors.Join(err, e)
		}
		return int64(state.ExitCode()), nil
	})
}

func observe(ctx context.Context, pid int) error {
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
