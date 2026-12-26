package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"octact/core/ports"
)

var _ ports.Executor = platform{}

var (
	reopenFile     = kernel.NewProc("ReOpenFile")
	createJob      = kernel.NewProc("CreateJobObjectW")
	setJob         = kernel.NewProc("SetInformationJobObject")
	stopJob        = kernel.NewProc("TerminateJobObject")
	queryJob       = kernel.NewProc("QueryInformationJobObject")
	initAttributes = kernel.NewProc("InitializeProcThreadAttributeList")
	setAttribute   = kernel.NewProc("UpdateProcThreadAttribute")
	freeAttributes = kernel.NewProc("DeleteProcThreadAttributeList")
	resumeThread   = kernel.NewProc("ResumeThread")
	imageName      = kernel.NewProc("QueryFullProcessImageNameW")
)

// Runs exclusively in the separately provisioned low privilege helper.
// Never start under an elevated, unrestricted or LocalSystem token.
func (platform) Execute(ctx context.Context, c ports.Command) (int64, error) {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return 0, ports.ErrIsolation
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return 0, ports.ErrIsolation
	}
	sid, err := user.User.Sid.String()
	if err != nil || sid == "S-1-5-18" || sid == "S-1-5-19" || sid == "S-1-5-20" {
		return 0, ports.ErrIsolation
	}
	for class, want := range map[uint32]uint32{syscall.TokenElevation: 0, syscall.TokenHasRestrictions: 1} {
		var flag, n uint32
		if syscall.GetTokenInformation(token, class, (*byte)(unsafe.Pointer(&flag)), 4, &n) != nil || flag != want {
			return 0, ports.ErrIsolation
		}
	}
	pins, err := c.Pin(platform{})
	if err != nil {
		return 0, err
	}
	defer pins.Close()
	if !immutableImage(pins.Program.(*handle)) {
		return 0, ports.ErrProgram
	}
	return runJob(ctx, c, pins)
}

// Check individual rights on the pinned object before taking our own
// deny-write lock. Sharing violations are not evidence of a safe ACL.
func immutableImage(image *handle) bool {
	defer runtime.KeepAlive(image)
	// Write data, append, delete, write DACL or take ownership.
	for _, right := range []uintptr{2, 4, 0x10000, 0x40000, 0x80000} {
		h, _, e := reopenFile.Call(image.Fd(), right, share|syscall.FILE_SHARE_DELETE, syscall.FILE_FLAG_OPEN_REPARSE_POINT)
		if syscall.Handle(h) != syscall.InvalidHandle {
			syscall.CloseHandle(syscall.Handle(h))
			return false
		}
		if e != syscall.ERROR_ACCESS_DENIED {
			return false
		}
	}
	return true
}

func runJob(ctx context.Context, c ports.Command, pins *ports.PinnedPaths) (int64, error) {
	path := filepath.FromSlash(c.Argv[0])
	if !strings.EqualFold(filepath.Ext(path), ".exe") {
		return 0, ports.ErrProgram
	}
	// Hold a deny-write and deny-delete handle through image creation.
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, ports.ErrProgram
	}
	fd, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, flags, 0)
	if err != nil {
		return 0, ports.ErrProgram
	}
	locked, err := inspect(fd, nil)
	if err != nil {
		return 0, ports.ErrProgram
	}
	defer locked.Close()
	if locked.ID() != pins.Program.ID() {
		return 0, ports.ErrProgram
	}
	job, _, err := createJob.Call(0, 0)
	if job == 0 {
		return 0, err
	}
	defer syscall.CloseHandle(syscall.Handle(job))
	// JOBOBJECT_EXTENDED_LIMIT_INFORMATION on win64. LimitFlags is at 16.
	var limits [18]uint64
	limits[2] = 0x2000 // JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if ok, _, err := setJob.Call(job, 9, uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits)); ok == 0 {
		return 0, err
	}
	return c.Capture(ctx, func(files []*os.File) (int64, error) {
		pi, err := spawn(ctx, c, files, job, name)
		if err != nil {
			return 0, err
		}
		defer syscall.CloseHandle(pi.Process)
		defer syscall.CloseHandle(pi.Thread)
		// Verify the actual suspended process (including image redirection)
		// before permitting its first user instruction.
		err = verifyImage(pi.Process, pins.Program.ID())
		if err == nil {
			err = c.BeforeStart()
		}
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			if n, _, e := resumeThread.Call(uintptr(pi.Thread)); uint32(n) != 1 {
				err = e
			}
		}
		for err == nil {
			if err = ctx.Err(); err != nil {
				break
			}
			event, e := syscall.WaitForSingleObject(pi.Process, 20)
			if e != nil {
				err = e
				break
			}
			if event == syscall.WAIT_OBJECT_0 {
				break
			}
		}
		// Also reap descendants which outlived a normally exiting leader.
		if e := terminate(job); e != nil {
			return 0, errors.Join(err, e)
		}
		if err != nil {
			return 0, err
		}
		var code uint32
		if err = syscall.GetExitCodeProcess(pi.Process, &code); err != nil {
			return 0, err
		}
		return int64(code), nil
	})
}

// ActiveProcesses can reach zero before process handles are signaled.
// Retain handles across termination so completion is positively observed.
func members(job uintptr) ([]syscall.Handle, error) {
	for size := 16; size <= 1<<20; size *= 2 {
		ids := make([]uintptr, size)
		ok, _, err := queryJob.Call(job, 3, uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids))*unsafe.Sizeof(ids[0]), 0)
		if ok == 0 {
			if err == syscall.ERROR_MORE_DATA {
				continue
			}
			return nil, err
		}
		var handles []syscall.Handle
		for _, id := range ids[1 : 1+(ids[0]>>32)] {
			h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(id))
			if err != nil {
				if err == syscall.Errno(87) {
					continue
				}
				return handles, err
			}
			handles = append(handles, h)
		}
		return handles, nil
	}
	return nil, os.ErrInvalid
}

func terminate(job uintptr) error {
	handles, lookup := members(job)
	for _, h := range handles {
		defer syscall.CloseHandle(h)
	}
	if ok, _, err := stopJob.Call(job, 1); ok == 0 {
		return err
	}
	until := time.Now().Add(5 * time.Second)
	for {
		var accounting [12]uint32
		if ok, _, err := queryJob.Call(job, 1, uintptr(unsafe.Pointer(&accounting)), unsafe.Sizeof(accounting), 0); ok == 0 {
			return err
		}
		if accounting[10] == 0 {
			for _, h := range handles {
				wait := time.Until(until)
				if wait <= 0 {
					return os.ErrDeadlineExceeded
				}
				event, err := syscall.WaitForSingleObject(h, uint32(wait.Milliseconds()))
				if err != nil {
					return err
				}
				if event != syscall.WAIT_OBJECT_0 {
					return os.ErrDeadlineExceeded
				}
			}
			return lookup
		}
		if time.Now().After(until) {
			return os.ErrDeadlineExceeded
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func verifyImage(proc syscall.Handle, expected ports.Identity) error {
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	ok, _, _ := imageName.Call(uintptr(proc), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return ports.ErrProgram
	}
	fd, err := syscall.CreateFile(&buf[0], syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, flags, 0)
	if err != nil {
		return ports.ErrProgram
	}
	h, err := inspect(fd, nil)
	if err != nil {
		return ports.ErrProgram
	}
	defer h.Close()
	if h.ID() != expected {
		return ports.ErrProgram
	}
	return nil
}

func commandLine(c ports.Command) (*uint16, error) {
	args := make([]string, len(c.Argv))
	for i, a := range c.Argv {
		args[i] = syscall.EscapeArg(a)
	}
	if c.CmdScript {
		// cmd /d /s /c removes exactly the enclosing pair. Its script is
		// shell text, not a CommandLineToArgvW argument.
		if len(args) != 5 {
			return nil, ports.ErrProgram
		}
		args[4] = "\"" + c.Argv[4] + "\""
	}
	return syscall.UTF16PtrFromString(strings.Join(args, " "))
}

func spawn(ctx context.Context, c ports.Command, files []*os.File, job uintptr, name *uint16) (syscall.ProcessInformation, error) {
	var pi syscall.ProcessInformation
	dir, err := syscall.UTF16PtrFromString(filepath.FromSlash(c.Dir))
	if err != nil {
		return pi, err
	}
	line, err := commandLine(c)
	if err != nil {
		return pi, err
	}
	env := utf16.Encode([]rune(strings.Join(c.Env, "\x00") + "\x00\x00"))
	current, err := syscall.GetCurrentProcess()
	if err != nil {
		return pi, err
	}
	var inherited [3]syscall.Handle
	for i, f := range files {
		if err = syscall.DuplicateHandle(current, syscall.Handle(f.Fd()), current, &inherited[i], 0, true, syscall.DUPLICATE_SAME_ACCESS); err != nil {
			return pi, err
		}
		defer syscall.CloseHandle(inherited[i])
	}
	var size uintptr
	initAttributes.Call(0, 2, 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 {
		return pi, os.ErrInvalid
	}
	buf := make([]byte, size)
	list := uintptr(unsafe.Pointer(&buf[0]))
	defer runtime.KeepAlive(buf)
	if ok, _, e := initAttributes.Call(list, 2, 0, uintptr(unsafe.Pointer(&size))); ok == 0 {
		return pi, e
	}
	defer freeAttributes.Call(list)
	// Explicit handle list and atomic job assignment at process creation.
	if ok, _, e := setAttribute.Call(list, 0, 0x20002, uintptr(unsafe.Pointer(&inherited)), unsafe.Sizeof(inherited), 0, 0); ok == 0 {
		return pi, e
	}
	if ok, _, e := setAttribute.Call(list, 0, 0x2000d, uintptr(unsafe.Pointer(&job)), unsafe.Sizeof(job), 0, 0); ok == 0 {
		return pi, e
	}
	si := struct {
		syscall.StartupInfo
		List *byte
	}{List: &buf[0]}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = syscall.STARTF_USESTDHANDLES | syscall.STARTF_USESHOWWINDOW
	si.StdInput, si.StdOutput, si.StdErr = inherited[0], inherited[1], inherited[2]
	const flags = syscall.CREATE_UNICODE_ENVIRONMENT | 0x80000 | 0x08000000 | 4 // extended, no window, suspended
	if err = c.BeforeStart(); err != nil {
		return pi, err
	}
	if err = ctx.Err(); err != nil {
		return pi, err
	}
	err = syscall.CreateProcess(name, line, nil, nil, true, flags, &env[0], dir, &si.StartupInfo, &pi)
	runtime.KeepAlive(inherited)
	runtime.KeepAlive(&job)
	return pi, err
}
