package main

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"octact/core/ports"
)

var _ ports.Host = platform{}
var _ ports.GUIHost = platform{}

func (platform) Secure(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	sid, e := currentUserSID()
	if e != nil {
		return e
	}
	ptr, e := syscall.UTF16PtrFromString(dir)
	if e != nil {
		return e
	}
	s, _ := syscall.UTF16PtrFromString("D:P(A;OICI;FA;;;" + sid + ")")
	var sa syscall.SecurityAttributes
	sa.Length = uint32(unsafe.Sizeof(sa))
	if ok, _, err := convertSD.Call(uintptr(unsafe.Pointer(s)), 1, uintptr(unsafe.Pointer(&sa.SecurityDescriptor)), 0); ok == 0 {
		return err
	}
	defer freeDescriptor(&sa)
	if e = syscall.CreateDirectory(ptr, &sa); e != nil && e != syscall.ERROR_ALREADY_EXISTS {
		return e
	}
	return verifyPrivate(dir, true, sid)
}

func (platform) CheckFile(path string) error {
	sid, e := currentUserSID()
	if e != nil {
		return e
	}
	return verifyPrivate(path, false, sid)
}

func verifyPrivate(path string, dir bool, sid string) error {
	name, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	h, e := syscall.CreateFile(name, 0x20000, share, nil, syscall.OPEN_EXISTING, flags, 0)
	if e != nil {
		return e
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	var info syscall.ByHandleFileInformation
	if syscall.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (info.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0) != dir || !dir && info.NumberOfLinks != 1 {
		return os.ErrPermission
	}
	sd, e := descriptor(f, 4)
	if e != nil {
		return e
	}
	off := int(binary.LittleEndian.Uint32(sd[16:]))
	if off < 20 || off+24 > len(sd) {
		return os.ErrPermission
	}
	acl := sd[off:]
	if binary.LittleEndian.Uint16(acl[4:]) != 1 || acl[8] != 0 || int(binary.LittleEndian.Uint16(acl[10:]))+8 > len(acl) {
		return os.ErrPermission
	}
	owner, e := (*syscall.SID)(unsafe.Pointer(&acl[16])).String()
	if e != nil || owner != sid {
		return os.ErrPermission
	}
	return nil
}

func (platform) Desktop() string {
	lib := syscall.NewLazyDLL("wtsapi32.dll")
	type session struct {
		id    uint32
		name  *uint16
		state uint32
	}
	var entries *session
	var count uint32
	ok, _, _ := lib.NewProc("WTSEnumerateSessionsW").Call(0, 0, 1, uintptr(unsafe.Pointer(&entries)), uintptr(unsafe.Pointer(&count)))
	if ok == 0 {
		return "windows"
	}
	defer lib.NewProc("WTSFreeMemory").Call(uintptr(unsafe.Pointer(entries)))
	for _, s := range unsafe.Slice(entries, count) {
		if s.id != 0 && s.state == 0 {
			return "windows"
		}
	}
	return "headless"
}

func (h platform) GUI(ctx context.Context) ports.Desktop {
	if h.Desktop() == "headless" {
		return nil
	}
	return newNativeGUI(ctx, "win")
}

func (platform) IsExclusiveTTY() bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(os.Stdin.Fd()), &mode) == nil
}

func (h platform) RevealSecret(ctx context.Context, b []byte) error {
	if ctx.Err() != nil || !h.IsExclusiveTTY() {
		return os.ErrPermission
	}
	f, e := os.OpenFile("CONOUT$", os.O_WRONLY, 0)
	if e != nil {
		return e
	}
	defer f.Close()
	if _, e = f.Write(b); e == nil {
		_, e = f.WriteString("\r\n")
	}
	return e
}

func (h platform) ReadSecretLine(ctx context.Context, prompt string) ([]byte, error) {
	if !h.IsExclusiveTTY() {
		return nil, os.ErrPermission
	}
	input := syscall.Handle(os.Stdin.Fd())
	var mode uint32
	if e := syscall.GetConsoleMode(input, &mode); e != nil {
		return nil, e
	}
	set := kernel.NewProc("SetConsoleMode")
	if ok, _, e := set.Call(uintptr(input), uintptr(mode&^4|2)); ok == 0 {
		return nil, e
	}
	defer set.Call(uintptr(input), uintptr(mode))
	if e := h.RevealSecret(ctx, []byte(prompt)); e != nil {
		return nil, e
	}
	var buf [2051]uint16
	defer clear(buf[:])
	var n uint32
	if e := syscall.ReadConsole(input, &buf[0], uint32(len(buf)), &n, nil); e != nil {
		return nil, e
	}
	if n == 0 || buf[n-1] != '\n' {
		return nil, os.ErrInvalid
	}
	return []byte(syscall.UTF16ToString(buf[:n])), ctx.Err()
}
