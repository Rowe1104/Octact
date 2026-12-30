package main

import (
	"os"
	"path/filepath"
	"strconv"
)

// The old, flat layout needs a one-time entry-point exchange. Record the
// original digests before Inno moves either file. Only a verified rerun of
// the same Setup may finish or unwind that exchange after a power loss.
func (s store) entries() []string {
	if s.kind == "desktop" {
		return []string{"octact-cli.exe", "Octact.exe"}
	}
	return []string{"octact-cli.exe"}
}
func imageHash(path string) (string, error) {
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return "", nil
	}
	if e != nil || !st.Mode().IsRegular() || !safe(path, false) || st.Size() > 64<<20 {
		return "", invalid
	}
	data, e := os.ReadFile(path)
	if e != nil {
		return "", e
	}
	return digest(data), nil
}
func (s store) journal(v version) error {
	a := selection{Current: v, Backup: map[string]string{}}
	for _, name := range s.entries() {
		old, e := imageHash(filepath.Join(s.root, name))
		if e != nil {
			return e
		}
		a.Backup[name] = old
	}
	return s.write("entries.dat", a)
}
func (s store) recoverEntries(m manifest, v version) error {
	a, e := s.read("entries.dat")
	dir := filepath.Join(s.root, ".octact-pending")
	if e != nil || a.Current != v || !safe(dir, true) {
		return invalid
	}
	current, e := s.read("current.dat")
	committed := e == nil && current.Current == v
	for i, name := range s.entries() {
		old, ok := a.Backup[name]
		if !ok {
			return invalid
		}
		dest := filepath.Join(s.root, name)
		saved := filepath.Join(dir, strconv.Itoa(i))
		actual, e := imageHash(dest)
		if e != nil {
			return e
		}
		backup, e := imageHash(saved)
		if e != nil {
			return e
		}
		want := m.Entries["setup-agent.exe"]
		if i == 1 {
			want = m.Entries["setup-gui.exe"]
		}
		if backup == "" {
			if actual != old && actual != want {
				return invalid
			}
			continue
		}
		if backup != old || actual != "" && actual != want {
			return invalid
		}
		if committed && actual == want {
			if os.Remove(saved) != nil {
				if i != 0 || os.Rename(saved, dest+"."+old+".old") != nil {
					return invalid
				}
			}
		} else {
			if actual != "" && os.Remove(dest) != nil {
				return invalid
			}
			if os.Rename(saved, dest) != nil {
				return invalid
			}
		}
	}
	os.Remove(filepath.Join(dir, "targets.txt"))
	if os.Remove(dir) != nil {
		return invalid
	}
	s.log("entry exchange recovered")
	return os.Remove(s.path("entries.dat"))
}
