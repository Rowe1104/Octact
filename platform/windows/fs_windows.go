package main

import (
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"octact/core/ports"
)

var _ ports.StateFS = platform{}
var _ ports.FileSystem = platform{}

var (
	kernel     = syscall.NewLazyDLL("kernel32.dll")
	moveFileEx = kernel.NewProc("MoveFileExW")
	driveType  = kernel.NewProc("GetDriveTypeW")
	dosDevice  = kernel.NewProc("QueryDosDeviceW")
	ntCreate   = syscall.NewLazyDLL("ntdll.dll").NewProc("NtCreateFile")
)

// Share mode zero gives exclusive, crash-released ownership of a stable
// sidecar even while the snapshot itself is atomically replaced.
func (platform) Lock(path string) (io.Closer, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

func (platform) Replace(temp, target string) error {
	a, err := syscall.UTF16PtrFromString(temp)
	if err != nil {
		return err
	}
	b, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	// MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH, no copy fallback.
	ok, _, err := moveFileEx.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), 1|8)
	if ok == 0 {
		return err
	}
	return nil
}

type handle struct {
	enumeration sync.Mutex
	*os.File
	id ports.Identity
}

func (h *handle) ID() ports.Identity { return h.id }

const share = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE // hold against rename/delete
const flags = syscall.FILE_FLAG_BACKUP_SEMANTICS | syscall.FILE_FLAG_OPEN_REPARSE_POINT

func (platform) Volume(root string) (ports.Handle, error) {
	if len(root) != 3 || root[0] < 'A' || root[0] > 'Z' || root[1:] != ":/" {
		return nil, os.ErrInvalid
	}
	path, _ := syscall.UTF16PtrFromString(root[:2] + "\\")
	kind, _, _ := driveType.Call(uintptr(unsafe.Pointer(path)))
	drive, _ := syscall.UTF16PtrFromString(root[:2])
	var buf [512]uint16
	n, _, _ := dosDevice.Call(uintptr(unsafe.Pointer(drive)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	// Accept fixed local devices only, including neither SUBST nor mapped shares.
	if kind != 3 || n == 0 || !strings.HasPrefix(syscall.UTF16ToString(buf[:]), "\\Device\\HarddiskVolume") {
		return nil, os.ErrPermission
	}
	fd, err := syscall.CreateFile(path, syscall.GENERIC_READ, share, nil, syscall.OPEN_EXISTING, flags, 0)
	if err != nil {
		return nil, err
	}
	return inspect(fd, nil)
}

func (h *handle) Names() ([]string, error) {
	// DuplicateHandle shares the cursor. A new os.File starts enumeration
	// with a restart request, so serialize all scans of this directory.
	h.enumeration.Lock()
	defer h.enumeration.Unlock()
	proc, err := syscall.GetCurrentProcess()
	if err != nil {
		return nil, err
	}
	var fd syscall.Handle
	err = syscall.DuplicateHandle(proc, syscall.Handle(h.Fd()), proc, &fd, 0, false, syscall.DUPLICATE_SAME_ACCESS)
	runtime.KeepAlive(h)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "directory")
	defer f.Close()
	return f.Readdirnames(-1)
}

// NT ABI on both supported 64-bit targets. RootDirectory keeps the lookup
// relative to the held parent. Never reconstruct a path from its name.
type unicodeName struct {
	Length, MaximumLength uint16
	Buffer                *uint16
}
type attributes struct {
	Length            uint32
	Root              syscall.Handle
	Name              *unicodeName
	Flags             uint32
	Security, Quality uintptr
}

func (h *handle) Child(name string) (ports.Handle, error) {
	return h.openChild(name, syscall.GENERIC_READ, share)
}

func (h *handle) openChild(name string, access, sharing uintptr) (ports.Handle, error) {
	if !h.id.Directory || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "\\/:") {
		return nil, os.ErrInvalid
	}
	u, err := syscall.UTF16FromString(name)
	if err != nil || len(u) > 256 {
		return nil, os.ErrInvalid
	}
	s := unicodeName{uint16(2 * (len(u) - 1)), uint16(2 * len(u)), &u[0]}
	a := attributes{Root: syscall.Handle(h.Fd()), Name: &s, Flags: 0x1000} // OBJ_DONT_REPARSE
	a.Length = uint32(unsafe.Sizeof(a))
	var fd syscall.Handle
	var status [2]uintptr
	const open = 1
	const options = 0x00200000 | 0x20 // FILE_OPEN_REPARSE_POINT | FILE_SYNCHRONOUS_IO_NONALERT
	code, _, _ := ntCreate.Call(uintptr(unsafe.Pointer(&fd)), access|syscall.SYNCHRONIZE,
		uintptr(unsafe.Pointer(&a)), uintptr(unsafe.Pointer(&status)), 0, 0, sharing, open, options, 0, 0)
	runtime.KeepAlive(h)
	if uint32(code) == 0xc0000034 {
		return nil, os.ErrNotExist
	} // STATUS_OBJECT_NAME_NOT_FOUND
	if uint32(code) == 0xc0000043 { // STATUS_SHARING_VIOLATION
		return nil, ports.ErrLocked
	}
	if code != 0 {
		return nil, os.ErrPermission
	}
	return inspect(fd, h)
}

func inspect(fd syscall.Handle, parent *handle) (ports.Handle, error) {
	f := os.NewFile(uintptr(fd), "pinned")
	var info syscall.ByHandleFileInformation
	kind, err := syscall.GetFileType(fd)
	if err != nil || kind != syscall.FILE_TYPE_DISK || syscall.GetFileInformationByHandle(fd, &info) != nil ||
		info.FileAttributes&(syscall.FILE_ATTRIBUTE_REPARSE_POINT|0x40) != 0 {
		f.Close()
		return nil, os.ErrPermission
	}
	id := ports.Identity{Volume: uint64(info.VolumeSerialNumber), File: uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow), Directory: info.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0}
	if id.File == 0 || parent != nil && parent.id.Volume != id.Volume || !id.Directory && info.NumberOfLinks != 1 {
		f.Close()
		return nil, os.ErrPermission
	}
	return &handle{File: f, id: id}, nil
}
