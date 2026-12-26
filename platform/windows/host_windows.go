package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"octact/core/ports"
)

var _ ports.Host = platform{}

func (platform) IPC(string) ports.LocalIPC {
	path, err := os.Executable()
	return localIPC{verifyServer: func(p ports.PeerIdentity, server string) bool {
		if err != nil || !p.Verified || !strings.EqualFold(path, server) {
			return false
		}
		a, e := os.Stat(path)
		b, f := os.Stat(server)
		return e == nil && f == nil && os.SameFile(a, b)
	}}
}
func (platform) Secure(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	self, e := (localIPC{}).CurrentIdentity()
	if e != nil {
		return e
	}
	ptr, e := syscall.UTF16PtrFromString(dir)
	if e != nil {
		return e
	}
	s, _ := syscall.UTF16PtrFromString("D:P(A;OICI;FA;;;" + self.AccountID + ")")
	var sa syscall.SecurityAttributes
	sa.Length = uint32(unsafe.Sizeof(sa))
	if ok, _, err := convertSD.Call(uintptr(unsafe.Pointer(s)), 1, uintptr(unsafe.Pointer(&sa.SecurityDescriptor)), 0); ok == 0 {
		return err
	}
	defer freeDescriptor(&sa)
	if e = syscall.CreateDirectory(ptr, &sa); e != nil && e != syscall.ERROR_ALREADY_EXISTS {
		return e
	}
	return verifyPrivate(dir, true, self.AccountID)
}
func (platform) CheckFile(path string) error {
	self, e := (localIPC{}).CurrentIdentity()
	if e != nil {
		return e
	}
	return verifyPrivate(path, false, self.AccountID)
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
	// Self-relative descriptor, DACL, one access-allowed ACE for this SID.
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

type dataBlob struct {
	size uint32
	data *byte
}

func (h platform) MasterKey(dir string, create bool) (key [32]byte, err error) {
	name := filepath.Join(dir, "vault")
	crypt := syscall.NewLazyDLL("crypt32.dll")
	proc := crypt.NewProc("CryptUnprotectData")
	var raw []byte
	if create {
		if _, e := os.Lstat(name); !os.IsNotExist(e) {
			return key, os.ErrPermission
		}
		rand.Read(key[:])
		raw = key[:]
		proc = crypt.NewProc("CryptProtectData")
	} else {
		if h.CheckFile(name) != nil {
			return key, os.ErrPermission
		}
		raw, err = os.ReadFile(name)
		if err != nil || len(raw) == 0 || len(raw) > 16384 {
			return key, os.ErrPermission
		}
	}
	in := dataBlob{uint32(len(raw)), &raw[0]}
	var out dataBlob
	ok, _, e := proc.Call(uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&out)))
	runtime.KeepAlive(raw)
	if ok == 0 {
		return key, e
	}
	defer syscall.LocalFree(syscall.Handle(uintptr(unsafe.Pointer(out.data))))
	data := unsafe.Slice(out.data, out.size)
	defer clear(data)
	if create {
		return key, ports.SaveState(h, name, data)
	}
	if len(data) != len(key) {
		return key, os.ErrPermission
	}
	copy(key[:], data)
	return key, nil
}
func (platform) Desktop() string {
	// Session 0 alone is insufficient: check all active console/RDP sessions.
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
func (platform) Processes() (int, error) {
	h, e := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return 0, e
	}
	defer syscall.CloseHandle(h)
	var item syscall.ProcessEntry32
	item.Size = uint32(unsafe.Sizeof(item))
	n := 0
	for e = syscall.Process32First(h, &item); e == nil; e = syscall.Process32Next(h, &item) {
		n++
	}
	if e != syscall.ERROR_NO_MORE_FILES {
		return 0, e
	}
	return n, nil
}
func (platform) Review(ctx context.Context, action, detail string) bool {
	if ctx.Err() != nil {
		return false
	}
	title, _ := syscall.UTF16PtrFromString("Octact · " + action)
	body, _ := syscall.UTF16PtrFromString("Verify the full fingerprint, permissions and local state before authorizing.\n" + detail)
	result, _, _ := syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(body)), uintptr(unsafe.Pointer(title)), 0x134)
	return result == 6 && ctx.Err() == nil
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

// The user daemon owns the vault and cannot serve as the isolated helper.
func (platform) Isolated() (ports.Executor, string, map[string]string) { return nil, "", nil }
