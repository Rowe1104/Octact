// The GUI entry has no console. Keep all authenticated endpoints, the
// indicator and the CLI on the exact same executable identity.
package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var digest string

func main() {
	if !start() {
		title, _ := syscall.UTF16PtrFromString("Octact")
		text, _ := syscall.UTF16PtrFromString("ERR_UNAVAILABLE · octact.exe 缺失、已更改或无法启动")
		syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 16)
		os.Exit(50)
	}
}

func start() bool {
	if len(os.Args) != 1 && (len(os.Args) != 3 || os.Args[1] != "--instance-dir" || !filepath.IsAbs(os.Args[2])) {
		return false
	}
	exe, e := os.Executable()
	if e != nil {
		return false
	}
	path := filepath.Join(filepath.Dir(exe), "octact.exe")
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return false
	}
	data, e := os.ReadFile(path)
	if e != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return false
	}
	null, e := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if e != nil {
		return false
	}
	defer null.Close()
	p, e := os.StartProcess(path, append([]string{path, "desktop"}, os.Args[1:]...), &os.ProcAttr{Files: []*os.File{null, null, null}, Dir: filepath.Dir(path), Sys: &syscall.SysProcAttr{CreationFlags: 0x08000000}})
	if e != nil {
		return false
	}
	p.Release()
	return true
}
