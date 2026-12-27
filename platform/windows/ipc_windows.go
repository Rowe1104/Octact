package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"octact/core/ports"
)

var (
	ipcKernel      = syscall.NewLazyDLL("kernel32.dll")
	ipcAdvapi      = syscall.NewLazyDLL("advapi32.dll")
	createPipe     = ipcKernel.NewProc("CreateNamedPipeW")
	connectPipe    = ipcKernel.NewProc("ConnectNamedPipe")
	disconnectPipe = ipcKernel.NewProc("DisconnectNamedPipe")
	createEvent    = ipcKernel.NewProc("CreateEventW")
	getResult      = ipcKernel.NewProc("GetOverlappedResult")
	createMutex    = ipcKernel.NewProc("CreateMutexW")
	clientPID      = ipcKernel.NewProc("GetNamedPipeClientProcessId")
	serverPID      = ipcKernel.NewProc("GetNamedPipeServerProcessId")
	ipcImagename   = ipcKernel.NewProc("QueryFullProcessImageNameW")
	ipcConvertsd   = ipcAdvapi.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	ipcSetsecurity = ipcAdvapi.NewProc("SetKernelObjectSecurity")
	impersonate    = ipcAdvapi.NewProc("ImpersonateNamedPipeClient")
	threadToken    = ipcAdvapi.NewProc("OpenThreadToken")
	revert         = ipcAdvapi.NewProc("RevertToSelf")
)

const (
	// Specific read/write data, attributes, READ_CONTROL and SYNCHRONIZE.
	// Generic write includes FILE_CREATE_PIPE_INSTANCE (0x04).
	pipeAccess    = 0x12019b
	firstInstance = 0x80000
	rejectRemote  = 0x08
)

// The installer supplies a trusted image verifier (signature or pinned
// installation digest). There is no default trust for arbitrary same-SID peers.
type localIPC struct {
	verifyServer func(ports.PeerIdentity, string) bool
}

var _ ports.LocalIPC = localIPC{}

func identity(pid uint32) (ports.PeerIdentity, string, error) {
	var zero ports.PeerIdentity
	h, err := syscall.OpenProcess(0x1000|syscall.SYNCHRONIZE, false, pid)
	if err != nil {
		return zero, "", err
	}
	defer syscall.CloseHandle(h)
	var token syscall.Token
	if err := syscall.OpenProcessToken(h, syscall.TOKEN_QUERY, &token); err != nil {
		return zero, "", err
	}
	defer token.Close()
	account, err := tokenSID(token)
	if err != nil {
		return zero, "", err
	}
	var session, size uint32
	if err := syscall.GetTokenInformation(token, syscall.TokenSessionId, (*byte)(unsafe.Pointer(&session)), 4, &size); err != nil {
		return zero, "", err
	}
	buf := make([]uint16, 32768)
	size = uint32(len(buf))
	if ok, _, e := ipcImagename.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size))); ok == 0 {
		return zero, "", e
	}
	if state, err := syscall.WaitForSingleObject(h, 0); err != nil || state != syscall.WAIT_TIMEOUT {
		return zero, "", os.ErrPermission
	}
	return ports.PeerIdentity{AccountID: account, PID: int(pid), SessionID: session, Verified: true}, syscall.UTF16ToString(buf[:size]), nil
}
func tokenSID(t syscall.Token) (string, error) {
	u, err := t.GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String()
}
func (localIPC) CurrentIdentity() (ports.PeerIdentity, error) {
	p, _, err := identity(uint32(os.Getpid()))
	return p, err
}

type nativeIndicator struct {
	Digest     [32]byte
	Generation uint64
}

func (v nativeIndicator) VerifyIndicatorPeer(peer ports.PeerIdentity, c ports.IndicatorCreds) error {
	if c.Generation == 0 || v.Generation != c.Generation || peer.PID != c.PID || peer.PID == os.Getpid() || peer.SessionID != c.SessionID || !filepath.IsAbs(c.ExpectedBinary) {
		return os.ErrPermission
	}
	p, name, err := identity(uint32(peer.PID))
	if err != nil || p != peer || !strings.EqualFold(name, c.ExpectedBinary) {
		return os.ErrPermission
	}
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return err
	}
	if [32]byte(sum.Sum(nil)) != v.Digest {
		return os.ErrPermission
	}
	return nil
}

// Retain the ipcDescriptor until the ipcKernel has copied it.
func ipcDescriptor(sid, mask string) (*syscall.SecurityAttributes, error) {
	s, err := syscall.UTF16PtrFromString("D:P(A;;" + mask + ";;;" + sid + ")")
	if err != nil {
		return nil, err
	}
	var sa syscall.SecurityAttributes
	sa.Length = uint32(unsafe.Sizeof(sa))
	if ok, _, e := ipcConvertsd.Call(uintptr(unsafe.Pointer(s)), 1, uintptr(unsafe.Pointer(&sa.SecurityDescriptor)), 0); ok == 0 {
		return nil, e
	}
	return &sa, nil
}
func freeDescriptor(sa *syscall.SecurityAttributes) {
	_, _ = syscall.LocalFree(syscall.Handle(sa.SecurityDescriptor))
}

type instanceMutex struct {
	h       syscall.Handle
	release sync.Once
	err     error
}

func (l *instanceMutex) Release() error {
	l.release.Do(func() { l.err = syscall.CloseHandle(l.h) })
	return l.err
}
func (l localIPC) AcquireLock(id string) (ports.InstanceLock, bool, error) {
	if !ports.ValidInstanceID(id) {
		return nil, false, os.ErrInvalid
	}
	p, err := l.CurrentIdentity()
	if err != nil {
		return nil, false, err
	}
	sa, err := ipcDescriptor(p.AccountID, "GA")
	if err != nil {
		return nil, false, err
	}
	defer freeDescriptor(sa)
	name, _ := syscall.UTF16PtrFromString("Global\\Octact-" + id + "-owner")
	// Object lifetime, not thread ownership, elects the sole startup winner.
	h, _, e := createMutex.Call(uintptr(unsafe.Pointer(sa)), 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return nil, false, e
	}
	if e == syscall.ERROR_ALREADY_EXISTS {
		syscall.CloseHandle(syscall.Handle(h))
		return nil, false, nil
	}
	return &instanceMutex{h: syscall.Handle(h)}, true, nil
}

func address(id string, ep ports.IPCEndpoint) string {
	return "\\\\.\\pipe\\Octact-" + id + "-" + string(ep)
}

type listener struct {
	name   string
	ep     ports.IPCEndpoint
	sid    string
	ctx    context.Context
	cancel context.CancelFunc
	pool   chan syscall.Handle
	mu     sync.Mutex
}

func (l *listener) Address() string { return l.name }
func (l *listener) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cancel()
	var err error
	for {
		select {
		case h := <-l.pool:
			err = errors.Join(err, syscall.CloseHandle(h))
		default:
			return err
		}
	}
}
func (l *listener) put(h syscall.Handle) {
	l.mu.Lock()
	defer l.mu.Unlock()
	disconnectPipe.Call(uintptr(h))
	if l.ctx.Err() != nil {
		syscall.CloseHandle(h)
		return
	}
	l.pool <- h
}

func (l localIPC) Listen(id string, ep ports.IPCEndpoint) (ports.IPCListener, error) {
	if !ports.ValidInstanceID(id) || !ep.Valid() {
		return nil, os.ErrInvalid
	}
	p, err := l.CurrentIdentity()
	if err != nil {
		return nil, err
	}
	// Reserve every slot before publishing the listener. A competing server
	// occupying even one slot makes startup fail. Never reopen the ACL to grow.
	const slots = 8
	// Only the owner can bootstrap the fixed pool. Additional server handles
	// need FILE_CREATE_PIPE_INSTANCE and WRITE_DAC until all slots are reserved.
	sa, err := ipcDescriptor(p.AccountID, "0x16019f")
	if err != nil {
		return nil, err
	}
	defer freeDescriptor(sa)
	sealed, err := ipcDescriptor(p.AccountID, "0x12019b")
	if err != nil {
		return nil, err
	}
	defer freeDescriptor(sealed)
	ctx, cancel := context.WithCancel(context.Background())
	s := &listener{address(id, ep), ep, p.AccountID, ctx, cancel, make(chan syscall.Handle, slots), sync.Mutex{}}
	name, _ := syscall.UTF16PtrFromString(s.name)
	handles := make([]uintptr, 0, slots)
	for i := 0; i < slots; i++ {
		flags := uintptr(3 | syscall.FILE_FLAG_OVERLAPPED | 0x40000)
		if i == 0 {
			flags |= firstInstance
		}
		h, _, e := createPipe.Call(uintptr(unsafe.Pointer(name)), flags, rejectRemote, slots, 65536, 65536, 0, uintptr(unsafe.Pointer(sa)))
		if syscall.Handle(h) == syscall.InvalidHandle {
			s.Close()
			return nil, e
		}
		s.pool <- syscall.Handle(h)
		handles = append(handles, h)
	}
	for _, h := range handles {
		if ok, _, e := ipcSetsecurity.Call(h, 4, sealed.SecurityDescriptor); ok == 0 {
			s.Close()
			return nil, e
		}
	}
	return s, nil
}

// CancelIoEx must be followed by completion before buffers or OVERLAPPED
// storage are reused. One event per operation permits a full-duplex pipe.
func pipeIO(ctx context.Context, h syscall.Handle, buf []byte, write bool) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	event, _, e := createEvent.Call(0, 1, 0, 0)
	if event == 0 {
		return 0, e
	}
	defer syscall.CloseHandle(syscall.Handle(event))
	ov := &syscall.Overlapped{HEvent: syscall.Handle(event)}
	var n uint32
	var err error
	switch {
	case buf == nil:
		if ok, _, e := connectPipe.Call(uintptr(h), uintptr(unsafe.Pointer(ov))); ok != 0 || e == syscall.Errno(535) {
			return 0, nil
		} else {
			err = e
		}
	case write:
		err = syscall.WriteFile(h, buf, &n, ov)
	default:
		err = syscall.ReadFile(h, buf, &n, ov)
	}
	if err == syscall.ERROR_IO_PENDING {
		finished := make(chan struct{})
		stop := context.AfterFunc(ctx, func() { _ = syscall.CancelIoEx(h, ov); close(finished) })
		ok, _, e := getResult.Call(uintptr(h), uintptr(unsafe.Pointer(ov)), uintptr(unsafe.Pointer(&n)), 1)
		if !stop() {
			<-finished
		}
		runtime.KeepAlive(buf)
		if ok == 0 {
			return 0, e
		}
		err = nil
	}
	return int(n), err
}

type pipe struct {
	h        syscall.Handle
	ep       ports.IPCEndpoint
	peer     ports.PeerIdentity
	listener *listener
	ctx      context.Context
	cancel   context.CancelFunc
	once     sync.Once
	mu       sync.RWMutex
	read     sync.Mutex
	prefix   []byte
	deadline time.Time
}

func (p *pipe) HandshakeDeadline() time.Time { return p.deadline }
func (p *pipe) Peer() ports.PeerIdentity     { return p.peer }
func (p *pipe) Endpoint() ports.IPCEndpoint  { return p.ep }
func (p *pipe) Read(b []byte) (int, error) {
	p.read.Lock()
	defer p.read.Unlock()
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(b) == 0 {
		return 0, nil
	}
	if len(p.prefix) > 0 {
		b[0] = p.prefix[0]
		p.prefix = nil
		return 1, nil
	}
	return pipeIO(p.ctx, p.h, b, false)
}
func (p *pipe) Write(b []byte) (int, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(b) == 0 {
		return 0, nil
	}
	return pipeIO(p.ctx, p.h, b, true)
}
func (p *pipe) Close() error {
	var err error
	p.once.Do(func() {
		p.cancel()
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.listener != nil {
			p.listener.put(p.h)
		} else {
			err = syscall.CloseHandle(p.h)
		}
	})
	return err
}

func checkClientSID(h syscall.Handle, want string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, e := impersonate.Call(uintptr(h)); ok == 0 {
		return e
	}
	defer func() {
		if ok, _, _ := revert.Call(); ok == 0 {
			os.Exit(1)
		}
	}()
	var t syscall.Token
	if ok, _, e := threadToken.Call(^uintptr(1), syscall.TOKEN_QUERY, 1, uintptr(unsafe.Pointer(&t))); ok == 0 {
		return e
	}
	defer t.Close()
	sid, err := tokenSID(t)
	if err != nil || sid != want {
		return os.ErrPermission
	}
	return nil
}
func pipeIdentity(h syscall.Handle, proc *syscall.LazyProc, sid string) (ports.PeerIdentity, string, error) {
	var pid uint32
	if ok, _, e := proc.Call(uintptr(h), uintptr(unsafe.Pointer(&pid))); ok == 0 {
		return ports.PeerIdentity{}, "", e
	}
	p, name, err := identity(pid)
	if err != nil || p.AccountID != sid {
		return ports.PeerIdentity{}, "", os.ErrPermission
	}
	return p, name, nil
}

func (l *listener) Accept(ctx context.Context) (ports.IPCConn, error) {
	var h syscall.Handle
	select {
	case <-l.ctx.Done():
		return nil, os.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	case h = <-l.pool:
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(l.ctx, cancel)
	defer stop()
	if _, err := pipeIO(ctx, h, nil, false); err != nil {
		l.put(h)
		return nil, err
	}
	until := time.Now().Add(3 * time.Second)
	deadline, end := context.WithDeadline(ctx, until)
	defer end()
	// Impersonation refers to the last read. Preserve byte zero for the codec.
	first := make([]byte, 1)
	if n, err := pipeIO(deadline, h, first, false); err != nil || n != 1 {
		l.put(h)
		return nil, io.ErrUnexpectedEOF
	}
	if err := checkClientSID(h, l.sid); err != nil {
		l.put(h)
		return nil, err
	}
	p, _, err := pipeIdentity(h, clientPID, l.sid)
	if err != nil {
		l.put(h)
		return nil, err
	}
	life, closePipe := context.WithCancel(context.Background())
	return &pipe{h: h, peer: p, ep: l.ep, listener: l, prefix: first, deadline: until, ctx: life, cancel: closePipe}, nil
}

func (l localIPC) Dial(ctx context.Context, id string, ep ports.IPCEndpoint) (ports.IPCConn, error) {
	if l.verifyServer == nil || !ep.Valid() || !ports.ValidInstanceID(id) {
		return nil, os.ErrPermission
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	self, err := l.CurrentIdentity()
	if err != nil {
		return nil, err
	}
	name, _ := syscall.UTF16PtrFromString(address(id, ep))
	// SECURITY_SQOS_PRESENT | SECURITY_IDENTIFICATION limits impersonation.
	// A workbench refresh can open more admin reads than there are waiting
	// acceptors. Wait only for ERROR_PIPE_BUSY before a connection exists.
	// Never replay a handshake, an RPC, a management action or an emergency stop.
	var h syscall.Handle
	for delay := 5 * time.Millisecond; ; delay *= 2 {
		h, err = syscall.CreateFile(name, pipeAccess, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OVERLAPPED|0x110000, 0)
		if err == nil {
			break
		}
		if ep != ports.EndpointAdmin || err != syscall.Errno(231) || delay > 320*time.Millisecond {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
	peer, path, err := pipeIdentity(h, serverPID, self.AccountID)
	if err != nil || !l.verifyServer(peer, path) {
		syscall.CloseHandle(h)
		return nil, os.ErrPermission
	}
	life, cancel := context.WithCancel(context.Background())
	return &pipe{h: h, peer: peer, ep: ep, ctx: life, cancel: cancel}, nil
}
