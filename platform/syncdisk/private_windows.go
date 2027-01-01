//go:build octact_native

package syncdisk

import (
	"crypto/rand"
	"os"
	"path/filepath"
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

// Private validates the DACL on the actual opened object, including pins.
func (Disk) Private(f *os.File, root bool) error {
	st, err := f.Stat()
	if err != nil || !st.IsDir() && !st.Mode().IsRegular() {
		return os.ErrPermission
	}
	dir := st.IsDir()
	path := filepath.Clean(f.Name())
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
	if windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != dir {
		return os.ErrPermission
	}
	// Reopen without following the final reparse point. Check the identity
	// of the caller's still-open object before trusting this descriptor.
	var original windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &original) != nil ||
		original.VolumeSerialNumber != info.VolumeSerialNumber ||
		original.FileIndexHigh != info.FileIndexHigh || original.FileIndexLow != info.FileIndexLow ||
		info.FileIndexHigh == 0 && info.FileIndexLow == 0 {
		return os.ErrPermission
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	return checkACL(sd, sid, dir, root)
}

// NewPrivateTemp creates a protected directory without adopting existing paths.
func NewPrivateTemp(parent, prefix string) (string, error) {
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
