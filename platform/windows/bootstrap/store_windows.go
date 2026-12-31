// Package main is the stable Windows entry point. Setup runs its own verified
// copy from a private temporary directory, never the installed entry point.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	invalid    = errors.New("invalid installation")
	hexID      = regexp.MustCompile("^[a-f0-9]{64}$")
	tagPattern = regexp.MustCompile("^v[0-9]+[.][0-9]+[.][0-9]+$|^dev$")
	member     = regexp.MustCompile("^[a-zA-Z0-9_/-][a-zA-Z0-9_./-]*$")
	product    = "Octact"
)

const inventory = "resources/metadata/INSTALL.json"

type memberInfo struct {
	Path   string
	Size   int64
	SHA256 string
}
type manifest struct {
	Legacy          bool `json:",omitempty"`
	OctactInstaller string
	Files           []memberInfo
	Entries         map[string]string
}
type version struct{ ID, Tag string }
type selection struct {
	Current, Previous version
	Trial             string
	Failed            bool
	Next              map[string]string
	Retired           []version
	Backup            map[string]string
	Cleanup           []byte `json:",omitempty"`
}
type store struct{ root, kind string }

func (s store) path(name string) string { return filepath.Join(s.root, "resources", name) }
func (s store) dir(v version) string    { return s.path(filepath.Join("versions", v.ID)) }
func digest(b []byte) string            { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func wide(s string) *uint16             { p, _ := windows.UTF16PtrFromString(s); return p }

func safe(path string, dir bool) bool {
	a, e := windows.GetFileAttributes(wide(path))
	return e == nil && a&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 && (a&windows.FILE_ATTRIBUTE_DIRECTORY != 0) == dir
}
func mkdir(path string) error {
	if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if !safe(path, true) {
		return invalid
	}
	return nil
}
func (s store) lock(create bool) (*os.File, error) {
	if !filepath.IsAbs(s.root) || filepath.Clean(s.root) != s.root || filepath.Dir(s.root) == s.root {
		return nil, invalid
	}
	// Setup stages before Inno creates the destination. Walk from the volume
	// down so we never create a child through a rejected parent.
	var dirs []string
	for d := s.path("versions"); filepath.Dir(d) != d; d = filepath.Dir(d) {
		dirs = append(dirs, d)
	}
	for _, dir := range slices.Backward(dirs) {
		if safe(dir, true) {
			continue
		}
		if !create {
			return nil, invalid
		}
		if err := mkdir(dir); err != nil {
			return nil, err
		}
	}
	for i := 0; i < 150; i++ {
		h, err := windows.CreateFile(wide(s.path("switch.lock")), windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if err == nil {
			return os.NewFile(uintptr(h), "switch.lock"), nil
		}
		if err != windows.ERROR_SHARING_VIOLATION {
			return nil, err
		}
		time.Sleep(40 * time.Millisecond)
	}
	return nil, errors.New("busy")
}
func (s store) log(event string) {
	p := s.path("update.log")
	if !safe(s.path(""), true) {
		return
	}
	if st, e := os.Lstat(p); e == nil && (!safe(p, false) || st.Size() > 1<<20) {
		return
	}
	h, err := windows.CreateFile(wide(p), windows.FILE_APPEND_DATA, windows.FILE_SHARE_READ, nil, windows.OPEN_ALWAYS, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return
	}
	f := os.NewFile(uintptr(h), p)
	defer f.Close()
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) == nil && info.NumberOfLinks == 1 && info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		fmt.Fprintln(f, time.Now().UTC().Format(time.RFC3339), event)
	}
}

// Bind the pointer to the installing account, installation path and edition.
// No absolute or relative paths from disk are used as version identifiers.
func (s store) seal(name string, data []byte, encrypt bool) ([]byte, error) {
	if len(data) == 0 || len(data) > 64<<10 {
		return nil, invalid
	}
	salt := []byte(strings.ToLower(s.root) + "|" + name + "|" + s.kind + "|" + runtime.GOARCH)
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	entropy := windows.DataBlob{Size: uint32(len(salt)), Data: &salt[0]}
	var out windows.DataBlob
	var e error
	if encrypt {
		e = windows.CryptProtectData(&in, nil, &entropy, 0, nil, 1, &out)
	} else {
		e = windows.CryptUnprotectData(&in, nil, &entropy, 0, nil, 1, &out)
	}
	if e != nil {
		return nil, e
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return bytes.Clone(unsafe.Slice(out.Data, out.Size)), nil
}
func valid(v version) bool { return hexID.MatchString(v.ID) && tagPattern.MatchString(v.Tag) }
func (s store) read(name string) (selection, error) {
	var a selection
	p := s.path(name)
	st, e := os.Lstat(p)
	if e != nil {
		return a, e
	}
	if !safe(p, false) || st.Size() > 65536 {
		return a, invalid
	}
	data, e := os.ReadFile(p)
	if e != nil {
		return a, e
	}
	data, e = s.seal(name, data, false)
	if e != nil {
		return a, invalid
	}
	if json.Unmarshal(data, &a) != nil || a.Trial != "" && !hexID.MatchString(a.Trial) || !valid(a.Current) || (a.Previous.ID != "" && !valid(a.Previous)) {
		return selection{}, invalid
	}
	for _, v := range a.Retired {
		if !valid(v) {
			return selection{}, invalid
		}
	}
	return a, nil
}
func (s store) write(name string, a selection) error {
	raw, _ := json.Marshal(a)
	data, e := s.seal(name, raw, true)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(s.path(""), ".switch-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	if e = errors.Join(e, f.Close()); e != nil {
		return e
	}
	return windows.MoveFileEx(wide(f.Name()), wide(s.path(name)), windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}
func (s store) decode(raw []byte) (manifest, version, error) {
	var m manifest
	if len(raw) > 16384 || json.Unmarshal(raw, &m) != nil {
		return m, version{}, invalid
	}
	parts := strings.Fields(m.OctactInstaller)
	if len(parts) != 5 || parts[0] != "Octact" || parts[1] != s.kind || parts[3] != runtime.GOARCH || !tagPattern.MatchString(parts[2]) || len(m.Files) > 64 {
		return m, version{}, invalid
	}
	seen := map[string]bool{}
	for _, f := range m.Files {
		key := strings.ToLower(f.Path)
		if strings.HasSuffix(key, ".") || strings.Contains(key, "./") || !member.MatchString(f.Path) || !filepath.IsLocal(filepath.FromSlash(f.Path)) || filepath.ToSlash(filepath.Clean(f.Path)) != f.Path || strings.Contains(key, "..") || key == strings.ToLower(inventory) || seen[key] || f.Size <= 0 || f.Size > 96<<20 || !hexID.MatchString(f.SHA256) {
			return m, version{}, invalid
		}
		seen[key] = true
	}
	if !seen["octact-cli.exe"] || s.kind == "desktop" && !seen["octact.exe"] {
		return m, version{}, invalid
	}
	return m, version{digest(raw), parts[2]}, nil
}
func (s store) inventoryBytes(v version) ([]byte, error) {
	if !valid(v) || !safe(s.path("versions"), true) || !safe(s.dir(v), true) {
		return nil, invalid
	}
	for _, dir := range []string{"resources", "resources/metadata"} {
		if !safe(filepath.Join(s.dir(v), dir), true) {
			return nil, invalid
		}
	}
	p := filepath.Join(s.dir(v), inventory)
	if !safe(p, false) {
		return nil, invalid
	}
	st, e := os.Stat(p)
	if e != nil || st.Size() > 16384 {
		return nil, invalid
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 16385))
	if e != nil {
		return nil, e
	}
	if digest(b) != v.ID {
		return nil, invalid
	}
	return b, nil
}
func (s store) inspect(v version) (manifest, error) {
	b, e := s.inventoryBytes(v)
	if e != nil {
		return manifest{}, e
	}
	m, id, e := s.decode(b)
	if e != nil || id != v {
		return m, invalid
	}
	return m, nil
}
func pin(path string, size int64, sum string) (*os.File, error) {
	return openMember(path, size, sum, windows.GENERIC_READ, windows.FILE_SHARE_READ)
}

func openMember(path string, size int64, sum string, access, share uint32) (*os.File, error) {
	h, e := windows.CreateFile(wide(path), access, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(h), path)
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || info.NumberOfLinks != 1 || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		f.Close()
		return nil, invalid
	}
	hash := sha256.New()
	n, e := io.Copy(hash, io.LimitReader(f, size+1))
	if e != nil || n != size || fmt.Sprintf("%x", hash.Sum(nil)) != sum {
		f.Close()
		return nil, invalid
	}
	return f, nil
}

type pins []*os.File

func (p pins) close() {
	for _, f := range p {
		f.Close()
	}
}
func (s store) verify(v version) (pins, error) {
	m, e := s.inspect(v)
	if e != nil {
		return nil, e
	}
	var files pins
	for _, item := range m.Files {
		path := filepath.Join(s.dir(v), item.Path)
		for d := filepath.Dir(path); d != s.dir(v); d = filepath.Dir(d) {
			if !safe(d, true) {
				files.close()
				return nil, invalid
			}
		}
		f, e := pin(path, item.Size, item.SHA256)
		if e != nil {
			files.close()
			return nil, e
		}
		files = append(files, f)
	}
	return files, nil
}

// Only repair the existing per-user uninstall entry for this exact location.
func (s store) syncRecord(v version) error {
	key := "Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\" + product + "." + s.kind + "." + runtime.GOARCH + "_is1"
	k, e := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE|registry.SET_VALUE|registry.WOW64_64KEY)
	if e != nil {
		return e
	}
	defer k.Close()
	path, _, e := k.GetStringValue("Inno Setup: App Path")
	if e != nil || !strings.EqualFold(s.root, path) {
		return invalid
	}
	value, _, e := k.GetStringValue("DisplayVersion")
	if e == nil && value == v.Tag {
		return nil
	}
	if e = k.SetStringValue("DisplayVersion", v.Tag); e != nil {
		return e
	}
	value, _, e = k.GetStringValue("DisplayVersion")
	if e != nil || value != v.Tag {
		return invalid
	}
	return nil
}
