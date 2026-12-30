package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"syscall"
	"unsafe"
)

func (platform) UpdateLock(path string, exclusive bool) (*os.File, error) {
	p, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	h, e := syscall.CreateFile(p, syscall.GENERIC_READ, share|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(h), path)
	how := uintptr(1)
	if exclusive {
		how |= 2
	}
	ov := syscall.Overlapped{OffsetHigh: 1}
	if ok, _, e := kernel.NewProc("LockFileEx").Call(uintptr(h), how, 0, 1, 0, uintptr(unsafe.Pointer(&ov))); ok == 0 {
		f.Close()
		return nil, e
	}
	return f, nil
}

func (platform) UpdateSafe(f *os.File) bool {
	var st syscall.ByHandleFileInformation
	return syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &st) == nil && st.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT == 0 && (st.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0 || st.NumberOfLinks == 1)
}

func (platform) UpdateMove(from *os.File, src string, to *os.File, dst string) error {
	for _, d := range []*os.File{from, to} {
		pinned, e := os.Lstat(d.Name())
		if e != nil || !pinned.IsDir() {
			return os.ErrPermission
		}
		opened, e := d.Stat()
		if e != nil || !os.SameFile(pinned, opened) {
			return os.ErrPermission
		}
	}
	a, e := syscall.UTF16PtrFromString(filepath.Join(from.Name(), src))
	if e != nil {
		return e
	}
	b, e := syscall.UTF16PtrFromString(filepath.Join(to.Name(), dst))
	if e != nil {
		return e
	}
	// MOVEFILE_WRITE_THROUGH only. Never replace an existing target.
	ok, _, e := moveFileEx.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), 8)
	if ok == 0 {
		return e
	}
	return nil
}

func (platform) UpdateDialog(body string, confirm bool) bool {
	lang := systemLanguage()
	flags := uintptr(0x40)
	if confirm {
		flags = 0x134
	}
	return lang.box(0, lang.text("Octact · 本机更新", "Octact · Local update"), body, flags) == 6
}

var setupName = regexp.MustCompile("^Octact-desktop-v(0|[1-9][0-9]{0,17})([.](0|[1-9][0-9]{0,17})){2}-windows-" + runtime.GOARCH + "-Setup[.]exe$")

var retiredCLI = regexp.MustCompile("^octact-cli[.]exe[.]([0-9a-f]{64})[.]old$")

// Setup may have renamed an image still mapped by an existing MCP session.
// Delete only the verified file, by handle. A live image will be retried on
// the next launch, without a service, a background process or a reboot.
func cleanRetiredCLI(exe string) {
	dir := filepath.Dir(exe)
	if filepath.Base(exe) != "octact-cli.exe" {
		return
	}
	if _, err := os.Stat(filepath.Join(dir, "resources", "metadata", "INSTALL.json")); err != nil {
		return
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if match := retiredCLI.FindStringSubmatch(entry.Name()); match != nil && entry.Type().IsRegular() {
			removeRetiredImage(filepath.Join(dir, entry.Name()), match[1])
		}
	}
}

func removeRetiredImage(path, digest string) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	const deleteAccess = 0x10000
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|deleteAccess, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	if !(platform{}).UpdateSafe(f) {
		return
	}
	sum := sha256.New()
	if n, err := io.Copy(sum, io.LimitReader(f, 64<<20+1)); err != nil || n > 64<<20 || hex.EncodeToString(sum.Sum(nil)) != digest {
		return
	}
	const fileDispositionInfo = 4
	remove := uint32(1)
	kernel.NewProc("SetFileInformationByHandle").Call(uintptr(h), fileDispositionInfo, uintptr(unsafe.Pointer(&remove)), 4)
}

func setupArgs(path string) []string {
	return []string{path, "/SILENT", "/SP-", "/SUPPRESSMSGBOXES", "/NORESTART", "/NOCLOSEAPPLICATIONS", "/OCTACT_RELAUNCH=1", "/OCTACT_INSTANCE=" + filepath.Dir(filepath.Dir(path)), "/OCTACT_PARENT=" + strconv.Itoa(os.Getpid())}
}

// Deny replacement and writes during the final hash check and process creation.
func (p platform) LaunchWindowsInstaller(path, expected string) error {
	if !filepath.IsAbs(path) || !setupName.MatchString(filepath.Base(path)) {
		return os.ErrInvalid
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	if !p.UpdateSafe(f) {
		return os.ErrInvalid
	}
	sum := sha256.New()
	if _, err = io.Copy(sum, f); err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != expected {
		return os.ErrInvalid
	}
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer null.Close()
	const detachedProcess = 0x8
	child, err := os.StartProcess(path, setupArgs(path), &os.ProcAttr{Dir: filepath.Dir(path), Files: []*os.File{null, null, null}, Sys: &syscall.SysProcAttr{CreationFlags: detachedProcess | syscall.CREATE_NEW_PROCESS_GROUP}})
	if err != nil {
		return err
	}
	// A successful launch must never be retried because handle release failed.
	_ = child.Release()
	return nil
}

func (platform) OpenUpdateTarget(target string) error {
	name, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	result, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW").Call(0, uintptr(unsafe.Pointer(wideText("open"))), uintptr(unsafe.Pointer(name)), 0, 0, 1)
	if result <= 32 {
		return os.ErrInvalid
	}
	return nil
}
