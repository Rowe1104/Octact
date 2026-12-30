package main

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var edition, gui string

func hidden() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
func main() {
	exe, e := os.Executable()
	if e != nil {
		os.Exit(50)
	}
	s := store{filepath.Dir(exe), edition}
	if filepath.Base(exe) == "setup-agent.exe" {
		if len(os.Args) == 3 && os.Args[1] == "uninstall" {
			s.root = os.Args[2]
			e = s.uninstall()
		} else if len(os.Args) == 4 {
			s.root = os.Args[2]
			e = s.install(os.Args[1], filepath.Join(filepath.Dir(exe), "payload.bin"), os.Args[3])
		} else {
			e = invalid
		}
		if e != nil {
			os.Exit(50)
		}
		return
	}
	if gui == "yes" && len(os.Args) != 1 && (len(os.Args) != 3 || os.Args[1] != "--instance-dir" || !filepath.IsAbs(os.Args[2])) {
		os.Exit(2)
	}
	code, e := s.launch()
	if e != nil {
		msg := "ERR_UPDATE · Octact could not start. Check the installation and retry Setup. / 无法启动，请检查安装并重试。"
		if gui == "yes" {
			windows.MessageBox(0, wide(msg), wide("Octact"), windows.MB_ICONERROR)
		} else {
			fmt.Fprintln(os.Stderr, msg)
		}
		os.Exit(50)
	}
	os.Exit(code)
}

func (s store) launch() (int, error) {
	guard, e := s.lock(false)
	if e != nil {
		return 0, e
	}
	defer guard.Close()
	if exists(filepath.Join(s.root, ".octact-pending")) {
		return 0, invalid
	}
	a, e := s.load()
	if e != nil {
		return 0, e
	}
	held, e := s.verify(a.Current)
	if e != nil {
		if e != invalid && !os.IsNotExist(e) {
			return 0, e
		}
		if s.rollback(a.Current.ID) != nil {
			return 0, e
		}
		a, e = s.load()
		if e != nil {
			return 0, e
		}
		held, e = s.verify(a.Current)
		if e != nil {
			return 0, e
		}
	}
	defer held.close()
	staging := exists(s.path("staged.dat"))
	// A crash can leave Setup's uninstall entry ahead of the selection.
	// Never repair it while another installer is between registration and commit.
	setupMutex := "Octact.Setup." + s.kind + "." + runtime.GOARCH
	h, mutexErr := windows.OpenMutex(windows.SYNCHRONIZE, false, wide(setupMutex))
	if mutexErr == nil {
		windows.CloseHandle(h)
	}
	if mutexErr == windows.ERROR_FILE_NOT_FOUND && (staging || exists(s.path("pending.dat"))) {
		// After a power loss, the atomic pointer decides which side committed.
		if s.syncRecord(a.Current) != nil {
			s.log("registration verification pending")
		}
	}
	if !staging && len(a.Retired) > 0 {
		s.collect(a)
	}
	exe := filepath.Join(s.dir(a.Current), "octact-cli.exe")
	if gui == "yes" {
		return s.desktop(exe, a, guard)
	}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	child, job, e := launchCLI(exe, os.Args[1:])
	if e != nil {
		if exists(s.path("pending.dat")) {
			_ = s.rollback(a.Current.ID)
		}
		return 0, e
	}
	defer windows.CloseHandle(job)
	defer windows.CloseHandle(child)
	guard.Close()
	if _, e = windows.WaitForSingleObject(child, windows.INFINITE); e != nil {
		return 0, e
	}
	var code uint32
	if e = windows.GetExitCodeProcess(child, &code); e != nil {
		return 0, e
	}
	if code == 0 && s.kind == "cli" && exists(s.path("pending.dat")) {
		if g, err := s.lock(false); err == nil {
			s.confirm(a)
			g.Close()
		}
	}
	return int(code), nil
}

// Assign the job at process creation, before any child instruction runs.
// Only stdio is inherited. A dead client cannot strand a stdio MCP server.
func launchCLI(exe string, args []string) (windows.Handle, windows.Handle, error) {
	job, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		return 0, 0, e
	}
	fail := func(e error) (windows.Handle, windows.Handle, error) { windows.CloseHandle(job); return 0, 0, e }
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, e = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); e != nil {
		return fail(e)
	}
	attrs, e := windows.NewProcThreadAttributeList(2)
	if e != nil {
		return fail(e)
	}
	defer attrs.Delete()
	const jobList = 0x2000d
	if e = attrs.Update(jobList, unsafe.Pointer(&job), unsafe.Sizeof(job)); e != nil {
		return fail(e)
	}
	var streams [3]windows.Handle
	var handles []windows.Handle
	for i, f := range []*os.File{os.Stdin, os.Stdout, os.Stderr} {
		if f == nil || f.Fd() == ^uintptr(0) || f.Fd() == 0 {
			continue
		}
		e = windows.DuplicateHandle(windows.CurrentProcess(), windows.Handle(f.Fd()), windows.CurrentProcess(), &streams[i], 0, true, windows.DUPLICATE_SAME_ACCESS)
		if e != nil {
			return fail(e)
		}
		defer windows.CloseHandle(streams[i])
		handles = append(handles, streams[i])
	}
	if len(handles) > 0 {
		if e = attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), uintptr(len(handles))*unsafe.Sizeof(job)); e != nil {
			return fail(e)
		}
	}
	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput, si.StdOutput, si.StdErr = streams[0], streams[1], streams[2]
	si.ProcThreadAttributeList = attrs.List()
	var pi windows.ProcessInformation
	line := windows.ComposeCommandLine(append([]string{exe}, args...))
	e = windows.CreateProcess(wide(exe), wide(line), nil, nil, len(handles) > 0, windows.EXTENDED_STARTUPINFO_PRESENT, nil, nil, &si.StartupInfo, &pi)
	if e != nil {
		return fail(e)
	}
	windows.CloseHandle(pi.Thread)
	return pi.Process, job, nil
}

func (s store) desktop(exe string, a selection, guard *os.File) (int, error) {
	ready, e := windows.CreateEvent(&windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), InheritHandle: 1}, 1, 0, nil)
	if e != nil {
		return 0, e
	}
	defer windows.CloseHandle(ready)
	null, e := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if e != nil {
		return 0, e
	}
	defer null.Close()
	sys := hidden()
	sys.AdditionalInheritedHandles = []syscall.Handle{syscall.Handle(ready)}
	env := []string{}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "OCTACT_READY_HANDLE=") {
			env = append(env, kv)
		}
	}
	env = append(env, "OCTACT_READY_HANDLE="+strconv.FormatUint(uint64(ready), 10))
	p, e := os.StartProcess(exe, append([]string{exe, "desktop"}, os.Args[1:]...), &os.ProcAttr{Dir: filepath.Dir(exe), Files: []*os.File{null, null, null}, Sys: sys, Env: env})
	if e != nil {
		if exists(s.path("pending.dat")) {
			_ = s.rollback(a.Current.ID)
		}
		return 0, e
	}
	defer p.Release()
	h, e := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(p.Pid))
	if e != nil {
		return 0, e
	}
	defer windows.CloseHandle(h)
	guard.Close()
	which, e := windows.WaitForMultipleObjects([]windows.Handle{ready, h}, false, 30000)
	if e != nil || which == uint32(windows.WAIT_TIMEOUT) {
		s.log("desktop readiness unknown")
		return 0, invalid
	}
	g, e := s.lock(false)
	if e != nil {
		return 0, e
	}
	defer g.Close()
	if which == 0 {
		s.confirm(a)
		return 0, nil
	}
	var code uint32
	if windows.GetExitCodeProcess(h, &code) == nil && code == 0 {
		s.log("existing desktop activated")
		return 0, nil
	}
	if exists(s.path("pending.dat")) {
		_ = s.rollback(a.Current.ID)
	}
	return 0, invalid
}
