package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"octact/core/ports"
)

var _ ports.SyncFS = platform{}

var (
	finalName   = kernel.NewProc("GetFinalPathNameByHandleW")
	freeBytes   = kernel.NewProc("GetDiskFreeSpaceExW")
	replaceFile = kernel.NewProc("ReplaceFileW")
	advapi      = syscall.NewLazyDLL("advapi32.dll")
	security    = advapi.NewProc("GetKernelObjectSecurity")
	setSecurity = advapi.NewProc("SetKernelObjectSecurity")
	convertSD   = advapi.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
)

// Only Win32 operations without a root-handle variant use final names.
// All ancestor handles, including the parent, deny delete sharing throughout.
func nativeName(dir ports.Handle, name string) (*uint16, error) {
	if !dir.ID().Directory || name == "." || name == ".." || strings.ContainsAny(name, "\\/:") {
		return nil, os.ErrInvalid
	}
	b := make([]uint16, 32768)
	n, _, err := finalName.Call(dir.(*handle).Fd(), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 0)
	runtime.KeepAlive(dir)
	if n == 0 || n >= uintptr(len(b)) {
		return nil, err
	}
	return syscall.UTF16PtrFromString(syscall.UTF16ToString(b[:n]) + "\\" + name)
}

func (platform) Available(dir ports.Handle) (uint64, error) {
	name, err := nativeName(dir, "")
	if err != nil {
		return 0, err
	}
	var size uint64
	ok, _, err := freeBytes.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&size)), 0, 0)
	if ok == 0 {
		return 0, err
	}
	return size, nil
}

// Do not accept ReplaceFile's ignore-ACL modes. Check owner, primary group
// and DACL again after publication, including their descriptor control bits.
func descriptor(f *os.File, mask uintptr) ([]byte, error) {
	b := make([]byte, 65536)
	var n uint32
	ok, _, err := security.Call(f.Fd(), mask, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&n)))
	runtime.KeepAlive(f)
	if ok == 0 || n > uint32(len(b)) || n < 20 {
		return nil, err
	}
	return b[:n], nil
}

func same(e ports.Entry) (ports.Handle, error) {
	h, err := e.Dir.Child(e.Name)
	if err != nil {
		return nil, err
	}
	if h.ID() != e.Expected {
		h.Close()
		return nil, os.ErrInvalid
	}
	return h, nil
}

func (platform) Read(e ports.Entry, strict bool) (io.ReadCloser, ports.Security, error) {
	var s ports.Security
	h, err := same(e)
	if err != nil {
		return nil, s, err
	}
	f := h.(*handle).File
	if strict {
		b, err := descriptor(f, 7)
		if err != nil {
			f.Close()
			return nil, s, err
		}
		sum := sha256.Sum256(b)
		s.Descriptor = hex.EncodeToString(sum[:])
		// ReplaceFile cannot transfer ownership to a different principal.
		b, err = descriptor(f, 3)
		if err != nil {
			f.Close()
			return nil, s, err
		}
		sum = sha256.Sum256(b)
		s.Principals = hex.EncodeToString(sum[:])
	}
	return f, s, nil
}

// A private transaction directory passes its restricted inheritable ACL
// to staged files and directories, even when the volume's defaults are broad.
func privateACL() (syscall.Handle, error) {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return 0, err
	}
	defer token.Close()
	u, err := token.GetTokenUser()
	if err != nil {
		return 0, err
	}
	sid, err := u.User.Sid.String()
	if err != nil {
		return 0, err
	}
	s, err := syscall.UTF16PtrFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + sid + ")")
	if err != nil {
		return 0, err
	}
	var sd syscall.Handle
	ok, _, err := convertSD.Call(uintptr(unsafe.Pointer(s)), 1, uintptr(unsafe.Pointer(&sd)), 0)
	if ok == 0 {
		return 0, err
	}
	return sd, nil
}

func (platform) Create(e ports.Entry, opt ports.CreateOptions) (ports.StagedFile, error) {
	if !e.Dir.ID().Directory || e.Name == "" || e.Name == "." || e.Name == ".." || strings.ContainsAny(e.Name, "\\/:") || opt.Executable {
		return nil, os.ErrInvalid
	}
	u, err := syscall.UTF16FromString(e.Name)
	if err != nil || len(u) > 256 {
		return nil, os.ErrInvalid
	}
	s := unicodeName{uint16(2 * (len(u) - 1)), uint16(2 * len(u)), &u[0]}
	a := attributes{Root: syscall.Handle(e.Dir.(*handle).Fd()), Name: &s, Flags: 0x1000}
	a.Length = uint32(unsafe.Sizeof(a))
	if opt.Private {
		sd, err := privateACL()
		if err != nil {
			return nil, err
		}
		defer syscall.LocalFree(sd)
		a.Security = uintptr(sd)
	}
	var fd syscall.Handle
	var status [2]uintptr
	options := uintptr(0x00200000 | 0x20 | 0x40)
	if opt.Directory {
		options = 0x00200000 | 0x20 | 1
	}
	// FILE_CREATE, never supersede an existing name.
	code, _, _ := ntCreate.Call(uintptr(unsafe.Pointer(&fd)), syscall.GENERIC_READ|syscall.GENERIC_WRITE|syscall.SYNCHRONIZE, uintptr(unsafe.Pointer(&a)), uintptr(unsafe.Pointer(&status)), 0, 0, share, 2, options, 0, 0)
	runtime.KeepAlive(e.Dir)
	if code != 0 {
		return nil, os.ErrPermission
	}
	if opt.Directory {
		return nil, syscall.CloseHandle(fd)
	}
	return os.NewFile(uintptr(fd), "staged"), nil
}

func (platform) Publish(from, to ports.Entry, backup string) error {
	if from.Dir.ID().Volume != to.Dir.ID().Volume || from.Name == "" || to.Name == "" {
		return os.ErrInvalid
	}
	src, err := same(from)
	if err != nil {
		return err
	}
	if err = src.Close(); err != nil {
		return err
	}
	a, err := nativeName(from.Dir, from.Name)
	if err != nil {
		return err
	}
	b, err := nativeName(to.Dir, to.Name)
	if err != nil {
		return err
	}
	if to.Expected == (ports.Identity{}) {
		// MOVEFILE_WRITE_THROUGH alone: no overwrite or cross-volume copy.
		ok, _, err := moveFileEx.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), 8)
		if ok == 0 {
			return err
		}
		return nil
	}
	if backup == "" || to.Expected.Directory || from.Expected.Directory {
		return os.ErrInvalid
	}
	if existing, err := from.Dir.Child(backup); err == nil {
		existing.Close()
		return os.ErrExist
	} else if !os.IsNotExist(err) {
		return err
	}
	c, err := nativeName(from.Dir, backup)
	if err != nil {
		return err
	}
	dst, err := same(to)
	if err != nil {
		return err
	}
	sd, err := descriptor(dst.(*handle).File, 7)
	if err != nil {
		dst.Close()
		return err
	}
	if err = dst.Close(); err != nil {
		return err
	}
	ok, _, err := replaceFile.Call(uintptr(unsafe.Pointer(b)), uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(c)), 0, 0, 0)
	if ok == 0 {
		return err
	}
	// Confirm both sides before changing the published DACL.
	old, err := same(ports.Entry{Dir: from.Dir, Name: backup, Expected: to.Expected})
	if err != nil {
		return err
	}
	if err = old.Close(); err != nil {
		return err
	}
	// ReplaceFile can merge inherited ACEs from the staging directory.
	// Restore the exact original DACL on the verified replacement handle.
	const writeDAC = 0x40000
	published, err := to.Dir.(*handle).openChild(to.Name, syscall.GENERIC_READ|writeDAC, share)
	if err != nil {
		return err
	}
	defer published.Close()
	if published.ID() != from.Expected {
		return os.ErrPermission
	}
	ok, _, err = setSecurity.Call(published.(*handle).Fd(), 4, uintptr(unsafe.Pointer(&sd[0])))
	if ok == 0 {
		return err
	}
	return nil
}

func (platform) Remove(e ports.Entry) error {
	h, err := same(e)
	if err != nil {
		return err
	}
	if err = h.Close(); err != nil {
		return err
	}
	name, err := nativeName(e.Dir, e.Name)
	if err != nil {
		return err
	}
	if e.Expected.Directory {
		return syscall.RemoveDirectory(name)
	}
	return syscall.DeleteFile(name)
}
