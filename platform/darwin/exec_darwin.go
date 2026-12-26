package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

var _ ports.Executor = platform{}

// Only the separately provisioned execution helper can implement this
// port. The runtime must verify its account and ACLs at admission.
func (platform) Execute(ctx context.Context, c ports.Command) (int64, error) {
	if os.Geteuid() == 0 || os.Getuid() != os.Geteuid() {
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
	path, dir := c.Argv[0], c.Dir
	// Darwin has no execveat. Reject mutable lookup components and
	// compare the final native identities again at the dispatch boundary.
	if !protected(path) || !protected(filepath.Dir(dir)) {
		return 0, ports.ErrProgram
	}
	return c.Capture(ctx, func(files []*os.File) (int64, error) {
		fresh, err := c.Pin(platform{})
		if err != nil {
			return 0, err
		}
		defer fresh.Close()
		if fresh.Program.ID() != image.ID() || fresh.Directory.ID() != pins.Directory.ID() {
			return 0, ports.ErrProgram
		}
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

func protected(path string) bool {
	for {
		var st unix.Stat_t
		e := unix.Access(path, unix.W_OK)
		if e != unix.EACCES && e != unix.EROFS || unix.Lstat(path, &st) != nil || int(st.Uid) == os.Geteuid() || st.Mode&unix.S_IFMT == unix.S_IFLNK {
			return false
		}
		if path == "/" {
			return true
		}
		path = filepath.Dir(path)
	}
}

func observe(ctx context.Context, pid int) error {
	fd, err := unix.Kqueue()
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	unix.CloseOnExec(fd)
	change := []unix.Kevent_t{{Ident: uint64(pid), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT}}
	var events [1]unix.Kevent_t
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		ts := unix.NsecToTimespec(int64(20 * time.Millisecond))
		n, err := unix.Kevent(fd, change, events[:], &ts)
		if err == unix.ESRCH {
			return nil
		}
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		change = nil
		if n != 0 {
			if events[0].Flags&unix.EV_ERROR != 0 && events[0].Data != int64(unix.ESRCH) {
				return os.ErrInvalid
			}
			return nil
		}
	}
}
