package main

import (
	"encoding/binary"
	"io"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
	"octact/core/ports"
)

var _ ports.SyncFS = platform{}

func dirFD(d ports.Handle) int { return int(d.(*handle).Fd()) }
func valid(e ports.Entry) bool {
	return e.Dir.ID().Directory && e.Name != "" && e.Name != "." && e.Name != ".." && !strings.Contains(e.Name, "/")
}

func flush(d ports.Handle) error {
	fd, err := unix.Openat(dirFD(d), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return unix.Fsync(fd)
}

func (platform) Available(d ports.Handle) (uint64, error) {
	var s unix.Statfs_t
	if err := unix.Fstatfs(dirFD(d), &s); err != nil {
		return 0, err
	}
	return uint64(s.Bavail) * uint64(s.Bsize), nil
}

// Darwin ACLs are not ordinary xattrs. Ask the kernel for the extended
// security attrreference and reject non-empty or unrecognized responses.
// Neither package exposes a Go fgetattrlist wrapper. Use the Darwin trap
// from syscall alongside Syscall6, keeping the lookup bound to the open fd.
func noACL(fd int) bool {
	attrs := unix.Attrlist{Bitmapcount: 5, Commonattr: unix.ATTR_CMN_EXTENDED_SECURITY}
	var result [12]byte
	_, _, errno := syscall.Syscall6(syscall.SYS_FGETATTRLIST, uintptr(fd), uintptr(unsafe.Pointer(&attrs)), uintptr(unsafe.Pointer(&result[0])), uintptr(len(result)), 0, 0)
	return errno == 0 && binary.LittleEndian.Uint32(result[:4]) == 12 && binary.LittleEndian.Uint32(result[8:]) == 0
}

func (platform) Read(e ports.Entry, strict bool) (io.ReadCloser, ports.Security, error) {
	var s ports.Security
	if !valid(e) || e.Expected.Directory && !strict {
		return nil, s, os.ErrInvalid
	}
	fd, err := unix.Openat(dirFD(e.Dir), e.Name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, s, err
	}
	h, err := inspect(fd, e.Dir.(*handle))
	if err != nil {
		return nil, s, err
	}
	var st unix.Stat_t
	if h.ID() != e.Expected || unix.Fstat(fd, &st) != nil {
		h.Close()
		return nil, s, os.ErrPermission
	}
	s = ports.Security{Mode: uint32(st.Mode) & 07777, Owner: st.Uid, Group: st.Gid}
	if strict {
		n, err := unix.Flistxattr(fd, nil)
		if err != nil || n != 0 || s.Mode&07000 != 0 || st.Flags != 0 || !noACL(fd) {
			h.Close()
			return nil, s, os.ErrPermission
		}
	}
	return h.(*handle).File, s, nil
}

func (platform) Create(e ports.Entry, o ports.CreateOptions) (ports.StagedFile, error) {
	if !valid(e) {
		return nil, os.ErrInvalid
	}
	mode := uint32(0644)
	if o.Directory || o.Executable {
		mode = 0755
	}
	if o.Private {
		mode &= 0700
	}
	if o.Directory {
		if err := unix.Mkdirat(dirFD(e.Dir), e.Name, mode); err != nil {
			return nil, err
		}
		return nil, flush(e.Dir)
	}
	fd, err := unix.Openat(dirFD(e.Dir), e.Name, unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_WRONLY, mode)
	if err != nil {
		return nil, err
	}
	if old := o.Preserve; old != nil {
		// Never broaden access. Execute changes are limited to existing read bits.
		mode = old.Mode & 0666
		if o.Executable {
			mode |= (mode & 0444) >> 2
		}
		if old.Mode&0111 != 0 && o.Executable {
			mode = old.Mode
		}
		if unix.Fchown(fd, int(old.Owner), int(old.Group)) != nil || unix.Fchmod(fd, mode) != nil {
			unix.Close(fd)
			return nil, os.ErrPermission
		}
	}
	if err = flush(e.Dir); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), "staged"), nil
}

func verifyEntry(e ports.Entry) error {
	if !valid(e) {
		return os.ErrInvalid
	}
	h, err := e.Dir.Child(e.Name)
	if err != nil {
		return err
	}
	defer h.Close()
	if h.ID() != e.Expected {
		return os.ErrPermission
	}
	return nil
}

func rename(from, to ports.Entry, swap bool) error {
	flag := uint32(unix.RENAME_EXCL)
	if swap {
		flag = unix.RENAME_SWAP
	}
	if err := unix.RenameatxNp(dirFD(from.Dir), from.Name, dirFD(to.Dir), to.Name, flag); err != nil {
		return err
	}
	if err := flush(to.Dir); err != nil {
		return err
	}
	return flush(from.Dir)
}

// Exchange keeps the exact old inode even across a crash before the
// following exclusive rename. Neither path ever falls back to a copy.
func (platform) Publish(from, to ports.Entry, backup string) error {
	if !valid(to) || from.Dir.ID().Volume != to.Dir.ID().Volume || verifyEntry(from) != nil {
		return os.ErrInvalid
	}
	if to.Expected == (ports.Identity{}) {
		return rename(from, to, false)
	}
	save := ports.Entry{Dir: from.Dir, Name: backup}
	if !valid(save) || to.Expected.Directory || from.Expected.Directory || verifyEntry(to) != nil {
		return os.ErrPermission
	}
	if err := rename(from, to, true); err != nil {
		return err
	}
	from.Expected = to.Expected
	if err := verifyEntry(from); err != nil {
		return err
	}
	return rename(from, save, false)
}

func (platform) Remove(e ports.Entry) error {
	if err := verifyEntry(e); err != nil {
		return err
	}
	flag := 0
	if e.Expected.Directory {
		flag = unix.AT_REMOVEDIR
	}
	if err := unix.Unlinkat(dirFD(e.Dir), e.Name, flag); err != nil {
		return err
	}
	return flush(e.Dir)
}
