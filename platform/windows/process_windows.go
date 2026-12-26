package main

import (
	"errors"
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

// executionHost is provisioned only in a separate, ACL-restricted worker.
// Zero value, elevated tokens and mismatched service identities fail closed.
type executionHost struct{ sid string }

var _ ports.Processes = executionHost{}

func (h executionHost) authorize() error {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	sid, err := user.User.Sid.String()
	var elevated, size uint32
	if err != nil || sid != h.sid || sid == "S-1-5-18" || syscall.GetTokenInformation(token, syscall.TokenElevation, (*byte)(unsafe.Pointer(&elevated)), 4, &size) != nil || elevated != 0 {
		return os.ErrPermission
	}
	return nil
}

func (h executionHost) Start(c ports.Command) (ports.Process, error) {
	if err := h.authorize(); err != nil {
		return nil, err
	}
	return startJob(c, 0, true)
}

type jobProcess struct {
	job, process syscall.Handle
	birth        ports.Birth
	done         chan struct{}
	waitErr      error
	stop         func() error
}

func (p *jobProcess) Birth() ports.Birth { return p.birth }

func (p *jobProcess) Done() <-chan struct{} { return p.done }

var (
	createJob    = kernel.NewProc("CreateJobObjectW")
	setJob       = kernel.NewProc("SetInformationJobObject")
	queryJob     = kernel.NewProc("QueryInformationJobObject")
	terminateJob = kernel.NewProc("TerminateJobObject")
	initAttrs    = kernel.NewProc("InitializeProcThreadAttributeList")
	updateAttr   = kernel.NewProc("UpdateProcThreadAttribute")
	deleteAttrs  = kernel.NewProc("DeleteProcThreadAttributeList")
	resumeThread = kernel.NewProc("ResumeThread")
)

func creation(h syscall.Handle) (uint64, error) {
	var birth, exit, kernelTime, user syscall.Filetime
	err := syscall.GetProcessTimes(h, &birth, &exit, &kernelTime, &user)
	return uint64(birth.HighDateTime)<<32 | uint64(birth.LowDateTime), err
}

func (p *jobProcess) Stop(expected ports.Birth) error {
	if p.birth != expected {
		return os.ErrInvalid
	}
	return p.stop()
}

func (p *jobProcess) terminate() error {
	defer syscall.CloseHandle(p.job)
	defer syscall.CloseHandle(p.process)
	stamp, err := creation(p.process)
	if err != nil || stamp != p.birth.Started {
		return os.ErrInvalid
	}
	if ok, _, err := terminateJob.Call(uintptr(p.job), 1); ok == 0 {
		return err
	}
	until := time.Now().Add(5 * time.Second)
	select {
	case <-p.done:
	case <-time.After(time.Until(until)):
		return os.ErrDeadlineExceeded
	}
	// JOBOBJECT_BASIC_ACCOUNTING_INFORMATION has four LARGE_INTEGERs,
	// TotalPageFaultCount, TotalProcesses, ActiveProcesses, TotalTerminated.
	var info struct {
		Times                             [4]int64
		Faults, Total, Active, Terminated uint32
	}
	for {
		if ok, _, err := queryJob.Call(uintptr(p.job), 1, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), 0); ok == 0 {
			return err
		}
		if info.Active == 0 {
			return p.waitErr
		}
		if time.Now().After(until) {
			return os.ErrDeadlineExceeded
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Pin each component against rename and reject reparse points. Hold the
// image with read sharing only until CreateProcess returns.
func pinNative(name string, dir, checkWrite bool) (func(), error) {
	vol := filepath.VolumeName(name)
	if len(vol) != 2 || !filepath.IsAbs(name) || filepath.Clean(name) != name || !dir && !strings.EqualFold(filepath.Ext(name), ".exe") {
		return nil, ports.ErrProgram
	}
	parent, err := (platform{}).Volume(strings.ToUpper(vol) + "/")
	if err != nil {
		return nil, ports.ErrProgram
	}
	pins := []ports.Handle{parent}
	release := func() {
		for _, p := range pins {
			p.Close()
		}
	}
	for _, part := range strings.Split(name[3:], "\\") {
		child, err := parent.Child(part)
		if err != nil {
			release()
			return nil, ports.ErrProgram
		}
		pins = append(pins, child)
		parent = child
	}
	if parent.ID().Directory != dir {
		release()
		return nil, ports.ErrProgram
	}
	if !dir {
		path, err := syscall.UTF16PtrFromString(name)
		if err != nil {
			release()
			return nil, ports.ErrProgram
		}
		if checkWrite {
			// Probe individual access bits. GENERIC_WRITE can be denied
			// even if the account may still overwrite the file's data.
			for _, right := range []uint32{2, 4, 0x40000, 0x80000} {
				fd, err := syscall.CreateFile(path, right, share, nil, syscall.OPEN_EXISTING, flags, 0)
				if err == nil {
					syscall.CloseHandle(fd)
				}
				if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
					release()
					return nil, ports.ErrProgram
				}
			}
		}
		fd, err := syscall.CreateFile(path, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, flags, 0)
		if err != nil {
			release()
			return nil, ports.ErrProgram
		}
		image, err := inspect(fd, nil)
		if err != nil {
			release()
			return nil, ports.ErrProgram
		}
		pins = append(pins, image)
		if image.ID() != parent.ID() {
			release()
			return nil, ports.ErrProgram
		}
	}
	return release, nil
}

func startJob(c ports.Command, console uintptr, checkWrite bool) (*jobProcess, error) {
	release, err := pinNative(c.Argv[0], false, checkWrite)
	if err != nil {
		return nil, err
	}
	defer release()
	releaseDir, err := pinNative(c.Dir, true, false)
	if err != nil {
		return nil, err
	}
	defer releaseDir()
	app, err := syscall.UTF16PtrFromString(c.Argv[0])
	if err != nil {
		return nil, err
	}
	dir, err := syscall.UTF16PtrFromString(c.Dir)
	if err != nil {
		return nil, err
	}
	escaped := make([]string, len(c.Argv))
	for i, v := range c.Argv {
		escaped[i] = syscall.EscapeArg(v)
	}
	line, err := syscall.UTF16PtrFromString(strings.Join(escaped, " "))
	if err != nil {
		return nil, err
	}
	job, _, err := createJob.Call(0, 0)
	if job == 0 {
		return nil, err
	}
	owned := false
	defer func() {
		if !owned {
			syscall.CloseHandle(syscall.Handle(job))
		}
	}()
	// JOBOBJECT_EXTENDED_LIMIT_INFORMATION on both supported 64-bit ABIs.
	var limits [18]uint64
	limits[2] = 0x2000 // JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if ok, _, err := setJob.Call(job, 9, uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits)); ok == 0 {
		return nil, err
	}
	count := uintptr(1)
	if console != 0 {
		count++
	}
	var size uintptr
	initAttrs.Call(0, count, 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 || size > 65536 {
		return nil, os.ErrInvalid
	}
	attrs := make([]byte, size)
	var pin runtime.Pinner
	pin.Pin(&attrs[0])
	defer pin.Unpin()
	list := uintptr(unsafe.Pointer(&attrs[0]))

	if ok, _, err := initAttrs.Call(list, count, 0, uintptr(unsafe.Pointer(&size))); ok == 0 {
		return nil, err
	}
	defer deleteAttrs.Call(list)
	// Atomic job assignment, even if the host crashes before ResumeThread.
	jobs := []uintptr{job}
	pin.Pin(&jobs[0])
	if ok, _, err := updateAttr.Call(list, 0, 0x2000d, uintptr(unsafe.Pointer(&jobs[0])), unsafe.Sizeof(job), 0, 0); ok == 0 {
		return nil, err
	}
	if console != 0 {
		if ok, _, err := updateAttr.Call(list, 0, 0x20016, console, unsafe.Sizeof(console), 0, 0); ok == 0 {
			return nil, err
		}
	}
	si := struct {
		syscall.StartupInfo
		Attributes *byte
	}{Attributes: &attrs[0]}
	// Do not copy a redirected host's standard handles into the child.
	si.Flags = syscall.STARTF_USESTDHANDLES
	si.Cb = uint32(unsafe.Sizeof(si))
	if console == 0 {
		si.Flags |= syscall.STARTF_USESHOWWINDOW
	}
	var pi syscall.ProcessInformation
	var env [2]uint16
	if err = c.Check(); err != nil {
		return nil, err
	}
	launchFlags := uint32(0x80000 | 0x400 | 4)
	if console == 0 {
		launchFlags |= 0x08000000
	} // extended, Unicode, suspended, no window
	if err = syscall.CreateProcess(app, line, nil, nil, false, launchFlags, &env[0], dir, &si.StartupInfo, &pi); err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(pi.Thread)
	defer func() {
		if !owned {
			syscall.CloseHandle(pi.Process)
		}
	}()
	stamp, err := creation(pi.Process)
	if err != nil {
		return nil, err
	}
	if err = c.Check(); err != nil {
		return nil, err
	}
	if n, _, err := resumeThread.Call(uintptr(pi.Thread)); uint32(n) == 0xffffffff {
		return nil, err
	}
	owned = true
	p := &jobProcess{job: syscall.Handle(job), process: pi.Process, birth: ports.Birth{PID: int(pi.ProcessId), Started: stamp}, done: make(chan struct{})}
	p.stop = sync.OnceValue(p.terminate)
	go func() {
		_, p.waitErr = syscall.WaitForSingleObject(pi.Process, syscall.INFINITE)
		close(p.done)
	}()
	return p, nil
}
