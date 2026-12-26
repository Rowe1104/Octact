package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

// Only a separately provisioned execution host may instantiate the port.
// The zero value is never authorized.
type executionHost struct{ uid int }

var _ ports.Processes = executionHost{}

type group struct {
	leader  *os.Process
	birth   ports.Birth
	done    chan struct{}
	waitErr error
	stop    func() error
}

func (g *group) Birth() ports.Birth { return g.birth }

func (g *group) Done() <-chan struct{} { return g.done }

// Observe exit without reaping. The unreaped leader reserves the group ID
// until the last destructive operation. Never signal a group after Wait.
func (g *group) observe() {
	defer close(g.done)
	fd, err := unix.Kqueue()
	if err != nil {
		g.waitErr = err
		return
	}
	defer unix.Close(fd)
	unix.CloseOnExec(fd)
	var change unix.Kevent_t
	unix.SetKevent(&change, g.leader.Pid, unix.EVFILT_PROC, unix.EV_ADD|unix.EV_ONESHOT)
	change.Fflags = unix.NOTE_EXIT
	var events [1]unix.Kevent_t
	for {
		n, err := unix.Kevent(fd, []unix.Kevent_t{change}, events[:], nil)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n != 1 || events[0].Flags&unix.EV_ERROR != 0 {
			g.waitErr = os.ErrInvalid
		}
		return
	}
}

func (g *group) Stop(b ports.Birth) error {
	if g.birth != b || b.PID <= 1 || g.leader.Pid != b.PID {
		return os.ErrInvalid
	}
	return g.stop()
}

func (g *group) terminate() error {
	b := g.birth
	err := unix.Kill(-b.PID, unix.SIGKILL)
	if err != nil && err != unix.ESRCH {
		return err
	}
	until := time.Now().Add(5 * time.Second)
	select {
	case <-g.done:
	case <-time.After(time.Until(until)):
		return os.ErrDeadlineExceeded
	}
	_, err = g.leader.Wait()
	if err != nil || g.waitErr != nil {
		return errors.Join(err, g.waitErr)
	}
	for unix.Kill(-b.PID, 0) != unix.ESRCH {
		if time.Now().After(until) {
			return os.ErrDeadlineExceeded
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

func (h executionHost) Start(c ports.ManagedCommand) (ports.Process, error) {
	return h.start(c, nil)
}

func (h executionHost) start(c ports.ManagedCommand, tty *os.File) (*group, error) {
	if h.uid <= 0 || unix.Getuid() != h.uid || unix.Geteuid() != h.uid {
		return nil, os.ErrPermission
	}
	var held []ports.Handle
	defer func() {
		for _, v := range held {
			v.Close()
		}
	}()
	pin := func(name string, dir bool) (string, error) {
		if !filepath.IsAbs(name) || name != filepath.Clean(name) || name == "/" {
			return "", ports.ErrProgram
		}
		p, err := (platform{}).Volume("/")
		if err != nil {
			return "", ports.ErrProgram
		}
		held = append(held, p)
		prefix := "/"
		for _, part := range strings.Split(name[1:], "/") {
			if access := unix.Access(prefix, unix.W_OK); access != unix.EACCES && access != unix.EROFS {
				return "", ports.ErrProgram
			}
			p, err = p.Child(part)
			if err != nil {
				return "", ports.ErrProgram
			}
			held = append(held, p)
			prefix = filepath.Join(prefix, part)
		}
		if p.ID().Directory != dir {
			return "", ports.ErrProgram
		}
		fd := int(p.(*handle).Fd())
		var st unix.Stat_t
		access := unix.Access(name, unix.W_OK)
		if unix.Fstat(fd, &st) != nil || !dir && (st.Mode&06000 != 0 || int(st.Uid) == h.uid || unix.Access(name, unix.X_OK) != nil || access != unix.EACCES && access != unix.EROFS) {
			return "", ports.ErrProgram
		}
		// Darwin lacks /proc/self/fd execution. Require protected ancestors
		// and verify the final name has the held device/inode.
		var actual unix.Stat_t
		if unix.Lstat(name, &actual) != nil || actual.Dev != st.Dev || actual.Ino != st.Ino {
			return "", ports.ErrProgram
		}
		return name, nil
	}
	image, err := pin(c.Argv[0], false)
	if err != nil {
		return nil, err
	}
	dir, err := pin(c.Dir, true)
	if err != nil {
		return nil, err
	}
	sys := &syscall.SysProcAttr{Setpgid: true}
	if tty != nil {
		sys = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	}
	attr := &os.ProcAttr{Dir: dir, Files: []*os.File{tty, tty, tty}, Env: []string{"TERM=xterm-256color", "LANG=en_US.UTF-8"}, Sys: sys}
	if err = c.Check(); err != nil {
		return nil, err
	}
	start := time.Now()
	child, err := os.StartProcess(image, c.Argv, attr)
	if err != nil {
		return nil, err
	}
	g := &group{leader: child, birth: ports.Birth{PID: child.Pid, Started: uint64(start.UnixNano())}, done: make(chan struct{})}
	g.stop = sync.OnceValue(g.terminate)
	go g.observe()
	return g, nil
}
