//go:build linux || darwin

// Package uds implements the common POSIX user-mode endpoint lifecycle.
// Each launcher supplies its kernel-specific peer credential lookup.
package uds

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"octact/core/ports"
)

type PeerFunc func(int) (uid uint32, pid int, err error)
type Local struct {
	root  string
	peer  PeerFunc
	mu    sync.Mutex
	locks map[string]*lock
}

func New(root string, peer PeerFunc) *Local {
	return &Local{root: root, peer: peer, locks: make(map[string]*lock)}
}

var _ ports.LocalIPC = (*Local)(nil)

func (*Local) CurrentIdentity() (ports.PeerIdentity, error) {
	return ports.PeerIdentity{AccountID: strconv.Itoa(os.Geteuid()), PID: os.Getpid(), Verified: true}, nil
}

func owner(st os.FileInfo) uint32 { return st.Sys().(*syscall.Stat_t).Uid }
func own(st os.FileInfo) bool     { return owner(st) == uint32(os.Geteuid()) }
func directory(path string, create bool) error {
	// Walk from the filesystem root down. Never follow an unverified component.
	parent := filepath.Dir(path)
	if parent != path {
		if err := directory(parent, false); err != nil {
			return err
		}
	}
	if create {
		if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() || (!own(st) && owner(st) != 0) || st.Mode().Perm()&0022 != 0 {
		return os.ErrPermission
	}
	return nil
}
func (l *Local) dir(id string, create bool) (string, error) {
	if !ports.ValidInstanceID(id) || !filepath.IsAbs(l.root) || filepath.Clean(l.root) != l.root || l.root == "/" {
		return "", os.ErrInvalid
	}
	for _, path := range []string{l.root, filepath.Join(l.root, id)} {
		if err := directory(path, create); err != nil {
			return "", err
		}
		st, err := os.Lstat(path)
		if err != nil || !own(st) || st.Mode() != os.ModeDir|0700 {
			return "", os.ErrPermission
		}
	}
	return filepath.Join(l.root, id), nil
}

type lock struct {
	l         *Local
	file      *os.File
	id        string
	listeners int
}

func (k *lock) Release() error {
	k.l.mu.Lock()
	defer k.l.mu.Unlock()
	if k.l.locks[k.id] != k {
		return os.ErrClosed
	}
	if k.listeners != 0 {
		return syscall.EBUSY
	}
	delete(k.l.locks, k.id)
	return k.file.Close()
}
func (l *Local) AcquireLock(id string) (ports.InstanceLock, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.locks[id] != nil {
		return nil, false, nil
	}
	dir, err := l.dir(id, true)
	if err != nil {
		return nil, false, err
	}
	path := filepath.Join(dir, "owner.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, false, err
	}
	st, err := f.Stat()
	if err != nil || !own(st) || st.Mode() != 0600 || st.Sys().(*syscall.Stat_t).Nlink != 1 {
		f.Close()
		return nil, false, os.ErrPermission
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, err
	}
	k := &lock{l: l, file: f, id: id}
	l.locks[id] = k
	return k, true, nil
}

func socket() (int, error) {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		return -1, err
	}
	syscall.CloseOnExec(fd)
	if err := syscall.SetNonblock(fd, true); err != nil {
		syscall.Close(fd)
		return -1, err
	}
	return fd, nil
}
func checkedSocket(path string) (os.FileInfo, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !own(st) || st.Mode() != os.ModeSocket|0600 || st.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, os.ErrPermission
	}
	return st, nil
}
func removeSame(path string, old os.FileInfo) error {
	now, err := checkedSocket(path)
	if err != nil {
		return err
	}
	if !os.SameFile(old, now) {
		return os.ErrPermission
	}
	return os.Remove(path)
}
func clearStale(path string) error {
	old, err := checkedSocket(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	fd, err := socket()
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	// Only a definite refusal proves there is no listening owner. A full
	// backlog, permission error or inconclusive connect must preserve the path.
	if err := syscall.Connect(fd, &syscall.SockaddrUnix{Name: path}); !errors.Is(err, syscall.ECONNREFUSED) {
		return syscall.EADDRINUSE
	}
	return removeSame(path, old)
}

type listener struct {
	*os.File
	l      *Local
	ep     ports.IPCEndpoint
	st     os.FileInfo
	lease  *lock
	accept sync.Mutex
}

func (s *listener) Address() string { return s.Name() }
func (s *listener) Close() error {
	s.l.mu.Lock()
	defer s.l.mu.Unlock()
	if err := s.File.Close(); err != nil {
		return err
	}
	s.lease.listeners--
	return removeSame(s.Name(), s.st)
}

func (l *Local) Listen(id string, ep ports.IPCEndpoint) (ports.IPCListener, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !ep.Valid() || l.locks[id] == nil {
		return nil, os.ErrPermission
	}
	dir, err := l.dir(id, false)
	if err != nil {
		return nil, err
	}
	lockStat, err := os.Lstat(filepath.Join(dir, "owner.lock"))
	held, e := l.locks[id].file.Stat()
	if err != nil || e != nil || !os.SameFile(held, lockStat) {
		return nil, os.ErrPermission
	}
	path := filepath.Join(dir, string(ep)+".sock")
	if err := clearStale(path); err != nil {
		return nil, err
	}
	fd, err := socket()
	if err != nil {
		return nil, err
	}
	if err := syscall.Bind(fd, &syscall.SockaddrUnix{Name: path}); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	st, err := checkedSocket(path)
	if err != nil {
		syscall.Close(fd)
		return nil, err
	}
	if err := syscall.Listen(fd, 32); err != nil {
		syscall.Close(fd)
		return nil, errors.Join(err, removeSame(path, st))
	}
	lease := l.locks[id]
	lease.listeners++
	return &listener{File: os.NewFile(uintptr(fd), path), l: l, ep: ep, st: st, lease: lease}, nil
}

type conn struct {
	*os.File
	ep   ports.IPCEndpoint
	peer ports.PeerIdentity
}

func (c *conn) Peer() ports.PeerIdentity    { return c.peer }
func (c *conn) Endpoint() ports.IPCEndpoint { return c.ep }
func (l *Local) verified(fd int, ep ports.IPCEndpoint) (ports.IPCConn, error) {
	uid, pid, err := l.peer(fd)
	if err != nil || uid != uint32(os.Geteuid()) {
		syscall.Close(fd)
		return nil, os.ErrPermission
	}
	peer := ports.PeerIdentity{AccountID: strconv.Itoa(int(uid)), PID: pid, Verified: true}
	return &conn{os.NewFile(uintptr(fd), "octact-"+string(ep)), ep, peer}, nil
}

func (s *listener) Accept(ctx context.Context) (ports.IPCConn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.accept.Lock()
	defer s.accept.Unlock()
	raw, err := s.SyscallConn()
	if err != nil {
		return nil, err
	}
	// The poller wakes on cancellation or listener close without leaving an
	// accept goroutine or changing the process-wide umask.
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { _ = s.SetReadDeadline(time.Now()); close(done) })
	defer func() {
		if !stop() {
			<-done
		}
		_ = s.SetReadDeadline(time.Time{})
	}()
	var fd int
	var acceptErr error
	err = raw.Read(func(h uintptr) bool {
		syscall.ForkLock.RLock()
		defer syscall.ForkLock.RUnlock()
		fd, _, acceptErr = syscall.Accept(int(h))
		if acceptErr == nil {
			syscall.CloseOnExec(fd)
		}
		return acceptErr != syscall.EAGAIN && acceptErr != syscall.EINTR
	})
	if err != nil {
		return nil, err
	}
	if acceptErr != nil {
		return nil, acceptErr
	}
	if err := syscall.SetNonblock(fd, true); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	return s.l.verified(fd, s.ep)
}

func (l *Local) Dial(ctx context.Context, id string, ep ports.IPCEndpoint) (ports.IPCConn, error) {
	if !ep.Valid() {
		return nil, os.ErrInvalid
	}
	dir, err := l.dir(id, false)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, string(ep)+".sock")
	if _, err := checkedSocket(path); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fd, err := socket()
	if err != nil {
		return nil, err
	}
	if err := syscall.Connect(fd, &syscall.SockaddrUnix{Name: path}); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	return l.verified(fd, ep)
}
