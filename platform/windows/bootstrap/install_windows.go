package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

func checkSpace(available, payload uint64) error {
	// Allow for the pointer, uninstall data, and directory allocation.
	const reserve = 16 << 20
	if available < reserve || available-reserve < payload {
		return windows.ERROR_DISK_FULL
	}
	return nil
}

func (s store) stage(data []byte) (version, error) {
	var none version
	end := bytes.IndexByte(data, '\n') + 1
	if end == 0 {
		return none, invalid
	}
	m, v, e := s.decode(data[:end])
	if e != nil {
		return none, e
	}
	for name, hash := range m.Entries {
		if name != "setup-agent.exe" && name != "setup-gui.exe" {
			return none, invalid
		}
		exe, _ := os.Executable()
		payload, e := os.ReadFile(filepath.Join(filepath.Dir(exe), name))
		if e != nil || digest(payload) != hash {
			return none, invalid
		}
	}
	target := s.dir(v)
	if _, err := os.Lstat(target); os.IsNotExist(err) {
		var free uint64
		if err = windows.GetDiskFreeSpaceEx(wide(s.path("versions")), &free, nil, nil); err != nil {
			return none, err
		}
		if err = checkSpace(free, uint64(len(data))); err != nil {
			return none, err
		}
		tmp, err := os.MkdirTemp(s.path("versions"), ".stage-")
		if err != nil {
			return none, err
		}
		defer os.RemoveAll(tmp) // exclusively created and never named by a pointer
		if err = put(tmp, inventory, data[:end]); err != nil {
			return none, err
		}
		data = data[end:]
		for _, item := range m.Files {
			if int64(len(data)) < item.Size || digest(data[:item.Size]) != item.SHA256 {
				return none, invalid
			}
			if err = put(tmp, item.Path, data[:item.Size]); err != nil {
				return none, err
			}
			data = data[item.Size:]
		}
		if len(data) != 0 {
			return none, invalid
		}
		if err = windows.MoveFileEx(wide(tmp), wide(target), windows.MOVEFILE_WRITE_THROUGH); err != nil {
			return none, err
		}
	}
	held, e := s.verify(v)
	if e != nil {
		return none, e
	}
	defer held.close()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(target, "octact-cli.exe"), "version")
	cmd.Dir = target
	cmd.SysProcAttr = hidden()
	out, e := cmd.Output()
	if e != nil || !strings.HasPrefix(string(out), "Octact "+v.Tag+" windows/") {
		return none, invalid
	}
	s.log("staged " + v.Tag)
	return v, nil
}

func put(root, name string, data []byte) error {
	dst := filepath.Join(root, name)
	if e := os.MkdirAll(filepath.Dir(dst), 0700); e != nil {
		return e
	}
	f, e := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	return closeErr
}

func (s store) load() (selection, error) {
	a, e := s.read("current.dat")
	if e == nil {
		return a, nil
	}
	if e != invalid && !os.IsNotExist(e) {
		return selection{}, e
	}
	b, err := s.read("good.dat")
	if err != nil {
		return selection{}, e
	}
	held, err := s.verify(b.Current)
	if err != nil {
		return selection{}, err
	}
	held.close()
	if err = s.write("current.dat", b); err != nil {
		return selection{}, err
	}
	if s.syncRecord(b.Current) != nil {
		s.log("registration repair pending")
	}
	s.log("recovered pointer " + b.Current.Tag)
	return b, nil
}
func (s store) publish(a selection) error {
	held, e := s.verify(a.Current)
	if e != nil {
		return e
	}
	defer held.close()
	if e = s.write("current.dat", a); e != nil {
		return e
	}
	s.log("selected " + a.Current.Tag)
	return nil
}
func (s store) rollback(id string) error {
	a, e := s.read("current.dat")
	if e != nil || a.Current.ID != id || !valid(a.Previous) {
		return invalid
	}
	a.Retired = append(a.Retired, a.Current)
	a.Current, a.Previous = a.Previous, version{}
	if e = s.publish(a); e != nil {
		return e
	}
	s.log("rolled back " + a.Current.Tag)
	if e = s.write("good.dat", a); e != nil {
		return e
	}
	if e = s.syncRecord(a.Current); e != nil {
		s.log("registration repair pending")
	}
	return nil
}

// The installer's private copy supplies the hash from its compiled script.
// A staged tree alone never authorizes a launch.
func (s store) install(op, path, expected string) error {
	data, e := os.ReadFile(path)
	if e != nil || digest(data) != expected {
		return invalid
	}
	end := bytes.IndexByte(data, '\n') + 1
	if end == 0 {
		return invalid
	}
	manifest, v, e := s.decode(data[:end])
	if e != nil {
		return e
	}
	guard, e := s.lock(true)
	if e != nil {
		return e
	}
	defer guard.Close()
	if op == "journal" {
		return s.journal(v)
	}
	if op == "recover" {
		return s.recoverEntries(manifest, v)
	}
	if op == "abort" {
		staged, err := s.read("staged.dat")
		if err != nil || staged.Current != v {
			return invalid
		}
		if current, err := s.read("current.dat"); err == nil {
			if v != current.Current && v != current.Previous && s.removable(v) {
				s.remove(v)
			}
			os.Remove(s.path("staged.dat"))
			s.log("staging canceled")
		}
		return nil
	}
	if op == "resume" {
		st, err := s.read("staged.dat")
		if err != nil || st.Current != v {
			return invalid
		}
		return nil
	}
	if op == "stage" {
		if exists(s.path("current.dat")) || exists(s.path("good.dat")) {
			if _, err := s.load(); err != nil {
				return err
			}
		}
		if prior, err := s.read("staged.dat"); err == nil && prior.Current != v {
			current, err := s.read("current.dat")
			if err == nil && prior.Current != current.Current && prior.Current != current.Previous && s.removable(prior.Current) {
				s.remove(prior.Current)
			}
		}
		if e = s.write("staged.dat", selection{Current: v}); e != nil {
			return e
		}
		// The Inno mutex excludes a second installer. Readers keep launching
		// the current version during slow copies and the isolated version probe.
		guard.Close()
		if _, e = s.stage(data); e != nil {
			s.log("staging failed")
		}
		return e
	}
	if op != "commit" {
		return invalid
	}
	a, e := s.load()
	if e != nil && (!os.IsNotExist(e) || exists(s.path("good.dat"))) {
		return e
	}
	staged, err := s.read("staged.dat")
	if err != nil || staged.Current != v {
		return invalid
	}
	if !valid(a.Current) || exists(s.path("entries.dat")) {
		for i, name := range s.entries() {
			got, err := imageHash(filepath.Join(s.root, name))
			expected := manifest.Entries["setup-agent.exe"]
			if i == 1 {
				expected = manifest.Entries["setup-gui.exe"]
			}
			if err != nil || got != expected {
				return invalid
			}
		}
	}
	if a.Current != v {
		if valid(a.Previous) && a.Previous != v {
			a.Retired = append(a.Retired, a.Previous)
		}
		a.Previous, a.Current = a.Current, v
	}
	if valid(a.Previous) {
		// A further update may arrive before the first desktop was confirmed.
		// Never evict the last confirmed version in favour of an unproven one.
		if existing, err := s.read("good.dat"); err == nil && exists(s.path("pending.dat")) && existing.Current != v && existing.Current != a.Previous {
			if held, err := s.verify(existing.Current); err == nil {
				held.close()
				a.Retired = append(a.Retired, a.Previous)
				a.Previous = existing.Current
			}
		}
		if e = s.write("good.dat", selection{Current: a.Previous, Retired: append(append([]version{}, a.Retired...), v)}); e != nil {
			return e
		}
	}
	if e = s.write("pending.dat", a); e != nil {
		return e
	}
	if e = s.syncRecord(v); e != nil {
		s.log("registration verification failed")
		return e
	}
	if e = s.publish(a); e != nil {
		s.log("switch failed")
		return e
	}
	os.Remove(s.path("staged.dat"))
	if !valid(a.Previous) {
		if e = s.write("good.dat", a); e != nil {
			s.log("backup pending")
		}
	}
	s.collect(a)
	return nil
}
func exists(p string) bool { _, err := os.Lstat(p); return !os.IsNotExist(err) }

// Restrict deletion to inventoried files in an authenticated retired tree.
// A mapped image, open resource or unexpected file defers collection.
func (s store) removable(v version) bool {
	held, e := s.verify(v)
	if e != nil {
		return false
	}
	held.close()
	m, err := s.inspect(v)
	if err != nil {
		return false
	}
	for _, entry := range m.Files {
		p := filepath.Join(s.dir(v), entry.Path)
		h, e := windows.CreateFile(wide(p), windows.GENERIC_WRITE|windows.DELETE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if e != nil {
			return false
		}
		windows.CloseHandle(h)
	}
	return true
}
func (s store) remove(v version) bool {
	m, e := s.inspect(v)
	if e != nil {
		return false
	}
	// Constrain every deletion to the opened version root even if a parent
	// directory changes between the sharing probe and cleanup.
	root, e := os.OpenRoot(s.dir(v))
	if e != nil {
		return false
	}
	defer root.Close()
	for _, item := range m.Files {
		path := filepath.FromSlash(item.Path)
		if root.Remove(path) != nil {
			return false
		}
		for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
			if root.Remove(dir) != nil {
				break
			}
		}
	}
	if root.Remove(filepath.FromSlash(inventory)) != nil {
		return false
	}
	root.Remove(filepath.Join("resources", "metadata"))
	root.Remove("resources")
	root.Close()
	return os.Remove(s.dir(v)) == nil
}

func (s store) collect(a selection) {
	keep := []version{}
	seen := map[string]bool{a.Current.ID: true, a.Previous.ID: true}
	for _, v := range a.Retired {
		if seen[v.ID] {
			continue
		}
		seen[v.ID] = true
		if !exists(s.dir(v)) {
			continue
		}
		if !s.removable(v) || !s.remove(v) {
			keep = append(keep, v)
			s.log("deferred " + v.Tag)
		}
	}
	if len(keep) != len(a.Retired) {
		a.Retired = keep
		if s.write("current.dat", a) != nil {
			s.log("gc bookkeeping deferred")
		}
	}
}

// Only the uninstaller's copy in a temporary directory may invoke this path.
func (s store) uninstall() error {
	guard, e := s.lock(false)
	if e != nil {
		return e
	}
	defer guard.Close()
	a, e := s.load()
	if e != nil {
		return e
	}
	versions := append(a.Retired, a.Current, a.Previous)
	if st, err := s.read("staged.dat"); err == nil {
		versions = append(versions, st.Current)
	}
	for _, v := range versions {
		if valid(v) && exists(s.dir(v)) && !s.removable(v) {
			return invalid
		}
	}
	for _, v := range versions {
		if valid(v) && exists(s.dir(v)) && !s.remove(v) {
			return invalid
		}
	}
	for _, name := range []string{"entries.dat", "staged.dat", "pending.dat", "good.dat", "current.dat", "update.log"} {
		os.Remove(s.path(name))
	}
	return nil
}

func (s store) confirm(a selection) {
	if !exists(s.path("pending.dat")) {
		return
	}
	current, e := s.read("current.dat")
	if e != nil || current.Current != a.Current {
		return
	}
	if s.write("good.dat", current) == nil {
		os.Remove(s.path("pending.dat"))
		s.log("confirmed " + a.Current.Tag)
	}
}
