//go:build octact_native && octact_ice_lab

package p3field

import (
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func user() (*windows.SID, error) {
	token := windows.GetCurrentProcessToken()
	var elevated, n uint32
	if windows.GetTokenInformation(token, windows.TokenElevation, (*byte)(unsafe.Pointer(&elevated)), 4, &n) != nil || n != 4 || elevated != 0 {
		return nil, os.ErrPermission
	}
	u, err := token.GetTokenUser()
	if err != nil {
		return nil, err
	}
	sid := u.User.Sid
	if sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinLocalServiceSid) || sid.IsWellKnown(windows.WinNetworkServiceSid) {
		return nil, os.ErrPermission
	}
	return sid, nil
}

func checkACL(sd *windows.SECURITY_DESCRIPTOR, sid *windows.SID, dir, root bool) error {
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.Equals(sid) {
		return os.ErrPermission
	}
	control, _, err := sd.Control()
	if err != nil || root && control&windows.SE_DACL_PROTECTED == 0 {
		return os.ErrPermission
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount != 1 {
		return os.ErrPermission
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	const fullAccess = 0x1f01ff // FILE_ALL_ACCESS
	if windows.GetAce(acl, 0, &ace) != nil || ace == nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Mask != fullAccess {
		return os.ErrPermission
	}
	var flags uint8
	if dir {
		flags = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE
	}
	if root && ace.Header.AceFlags != flags || ace.Header.AceFlags&^windows.INHERITED_ACE != flags ||
		!(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(sid) {
		return os.ErrPermission
	}
	return nil
}

func verify(path string, dir, root bool) error {
	sid, err := user()
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != dir || !dir && info.NumberOfLinks != 1 {
		return os.ErrPermission
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	return checkACL(sd, sid, dir, root)
}

// newPrivateTemp creates a protected directory without adopting existing paths.
func newPrivateTemp(parent, prefix string) (string, error) {
	if !filepath.IsAbs(parent) || filepath.Base(prefix) != prefix || !filepath.IsLocal(prefix) {
		return "", os.ErrInvalid
	}
	sid, err := user()
	if err != nil {
		return "", err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + sid.String() + ")")
	if err != nil {
		return "", err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	dir := filepath.Join(parent, prefix+rand.Text())
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return "", err
	}
	if err = windows.CreateDirectory(name, &sa); err != nil {
		return "", err
	}
	return dir, nil
}

const drive = `E:\`

// Check the drive before walking any path. Reject remote drives, SUBST,
// aliases of the system volume and redirects in any component.
func preflight(exe string) string {
	if _, err := user(); err != nil {
		return "use an ordinary non-elevated account"
	}
	if !filepath.IsAbs(exe) || !strings.EqualFold(filepath.VolumeName(exe), "E:") {
		return "run from a local E: folder"
	}
	root, _ := windows.UTF16PtrFromString(drive)
	system, err := windows.GetSystemWindowsDirectory()
	if err != nil || windows.GetDriveType(root) != windows.DRIVE_FIXED {
		return "cannot verify local E: drive"
	}
	device := func(letter string) string {
		p, err := windows.UTF16PtrFromString(letter)
		var b [512]uint16
		if err != nil {
			return ""
		}
		if _, err := windows.QueryDosDevice(p, &b[0], uint32(len(b))); err != nil {
			return ""
		}
		return windows.UTF16ToString(b[:])
	}
	target, sys := device("E:"), device(filepath.VolumeName(system))
	if !strings.HasPrefix(target, `\Device\HarddiskVolume`) || sys == "" || strings.EqualFold(target, sys) {
		return "E: must be a local non-system volume"
	}
	var flags uint32
	if windows.GetVolumeInformation(root, nil, 0, nil, nil, &flags, nil, 0) != nil || flags&windows.FILE_PERSISTENT_ACLS == 0 {
		return "E: needs persistent private ACLs"
	}
	var available uint64
	if windows.GetDiskFreeSpaceEx(root, &available, nil, nil) != nil || available < 64<<20 {
		return "E: needs at least 64 MiB available"
	}
	path := drive
	for _, part := range strings.Split(exe[len(drive):], `\`) {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, ":/") {
			return "invalid executable path"
		}
		path = filepath.Join(path, part)
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return "invalid executable path"
		}
		attr, err := windows.GetFileAttributes(name)
		if err != nil || attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return "use a plain local E: folder without redirects"
		}
	}
	return ""
}

func newRoot(exe string) (string, error) {
	if preflight(exe) != "" {
		return "", os.ErrPermission
	}
	dir, err := newPrivateTemp(filepath.Dir(exe), "octact-p3-")
	if err != nil {
		return "", err
	}
	if err = verify(dir, true, true); err != nil {
		os.Remove(dir)
		return "", err
	}
	return dir, nil
}
func (Host) Private(path string, dir bool) error { return verify(path, dir, false) }

func (Host) Lock(path string) (io.Closer, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}
func (Host) Replace(temp, target string) error {
	a, err := windows.UTF16PtrFromString(temp)
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(a, b, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}
