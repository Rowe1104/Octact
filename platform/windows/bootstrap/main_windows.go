package main

import (
	"fmt"
	"os"
	"os/exec"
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
func desktopArgs(args []string) bool {
	return len(args) == 0 || len(args) == 1 && args[0] == "--autostart" && os.Getenv("OCTACT_HOME") == "" ||
		len(args) == 2 && args[0] == "--instance-dir" && filepath.IsAbs(args[1]) && filepath.Clean(args[1]) == args[1]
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
		if e == errCommitted {
			os.Exit(11)
		}
		if e != nil {
			os.Exit(50)
		}
		return
	}
	if gui == "yes" && !desktopArgs(os.Args[1:]) {
		os.Exit(2)
	}
	code, e := s.launch()
	if e != nil {
		msg := "ERR_UPDATE · Check resources/update.log and the selected version before retrying. / 启动失败，请先查看 resources/update.log 和当前版本。"
		if st, err := s.read("current.dat"); err == nil && st.Failed {
			msg = "ERR_UPDATE · No confirmed fallback. Retry the verified installer. / 暂无已确认的回退版本，请重试已校验的安装包。"
		}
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
	setupMutex := "Octact.Setup." + s.kind + "." + runtime.GOARCH
	h, mutexErr := windows.OpenMutex(windows.SYNCHRONIZE, false, wide(setupMutex))
	if mutexErr == nil {
		windows.CloseHandle(h)
	}
	idle := mutexErr == windows.ERROR_FILE_NOT_FOUND
	if exists(filepath.Join(s.root, ".octact-pending")) {
		if !idle {
			return 0, invalid
		}
		journal, err := s.read("entries.dat")
		if err != nil || len(journal.Next) == 0 {
			return 0, invalid
		}
		// An unfinished exchange must not fall through to unverified entries.
		if err = s.recoverEntries(manifest{}, journal.Current); err != nil {
			return 0, err
		}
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
	if idle {
		s.reconcile(a)
		if !exists(s.path("staged.dat")) && len(a.Retired) > 0 {
			s.collect(a)
		}
	}
	exe := filepath.Join(s.dir(a.Current), "octact-cli.exe")
	if gui == "yes" {
		m, err := s.inspect(a.Current)
		if err != nil {
			return 0, err
		}
		if m.Legacy {
			// Flat releases predate the readiness event. The entire original
			// signed-off payload is selected, including the digest-bound GUI.
			cmd := exec.Command(filepath.Join(s.dir(a.Current), "Octact.exe"), os.Args[1:]...)
			cmd.Dir = s.dir(a.Current)
			return 0, cmd.Run()
		}
		return s.desktop(exe, a, guard)
	}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	child, job, e := launchCLI(exe, os.Args[1:])
	if e != nil {
		if a.Trial != "" && s.kind == "cli" {
			_ = s.failedTrial(a)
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
	if code == 0 && s.kind == "cli" && (a.Trial != "" || a.Failed) {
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
		if !strings.HasPrefix(strings.ToUpper(kv), "OCTACT_READY_HANDLE=") && !strings.HasPrefix(strings.ToUpper(kv), "OCTACT_STARTUP_PIPE=") {
			env = append(env, kv)
		}
	}
	env = append(env, "OCTACT_READY_HANDLE="+strconv.FormatUint(uint64(ready), 10))
	// Only a new trial inherits a private one-way cancellation channel.
	// EOF means no cancellation. The child cannot address any other launch.
	var revoke *os.File
	if a.Trial != "" {
		r, w, err := os.Pipe()
		if err != nil {
			return 0, err
		}
		defer r.Close()
		defer w.Close()
		if err = syscall.SetHandleInformation(syscall.Handle(r.Fd()), syscall.HANDLE_FLAG_INHERIT, syscall.HANDLE_FLAG_INHERIT); err != nil {
			return 0, err
		}
		sys.AdditionalInheritedHandles = append(sys.AdditionalInheritedHandles, syscall.Handle(r.Fd()))
		env = append(env, "OCTACT_STARTUP_PIPE="+strconv.FormatUint(uint64(r.Fd()), 10))
		revoke = w
	}
	p, e := os.StartProcess(exe, append([]string{exe, "desktop"}, os.Args[1:]...), &os.ProcAttr{Dir: filepath.Dir(exe), Files: []*os.File{null, null, null}, Sys: sys, Env: env})
	if e != nil {
		if a.Trial != "" {
			_ = s.failedTrial(a)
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
	which, e := windows.WaitForMultipleObjects([]windows.Handle{ready, h}, false, 45000)
	if e != nil {
		s.log("desktop wait failed")
		return 0, e
	}
	g, e := s.lock(false)
	if e != nil {
		return 0, e
	}
	defer g.Close()
	// A second launch may have consumed the same trial while this one
	// waited for the lock. Never notify another child or stop a confirmed
	// selection. A late ready event must not outlive its superseded trial.
	if which == 0 || which == uint32(windows.WAIT_TIMEOUT) {
		if which == 0 {
			if err := s.confirm(a); err == nil {
				return 0, nil
			} else if err != invalid {
				return 0, err
			}
		} else {
			s.log("desktop readiness timeout; check running instance before retry")
		}
		if revoke != nil && s.expireDesktop(a) {
			if _, err := revoke.Write([]byte{1}); err != nil {
				s.log("expired desktop notification failed")
			} else {
				s.log("expired desktop cancellation sent")
			}
		}
		return 0, invalid
	}
	var code uint32
	if windows.GetExitCodeProcess(h, &code) == nil && code == 0 {
		s.log("existing desktop activated")
		return 0, nil
	}
	_ = s.failedTrial(a)
	return 0, invalid
}
