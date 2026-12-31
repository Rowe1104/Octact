package main

import (
	"os"
	"path/filepath"
	"strconv"
)

// The old, flat layout needs a one-time entry-point exchange. Record the
// original and incoming digests before Inno moves either file. Recovery
// need not assume the next Setup has the same payload as the first.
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
func (s store) journal(v version, m manifest) error {
	a := selection{Current: v, Backup: map[string]string{}, Next: m.Entries}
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
	if e != nil || !safe(dir, true) {
		return invalid
	}
	if len(a.Next) > 0 {
		m.Entries = a.Next
		v = a.Current
	} else if a.Current != v {
		return invalid
	}
	current, e := s.read("current.dat")
	committed := e == nil && current.Current == v
	// Both fixed launchers may already be mapped when Setup stops between
	// copying them and publishing the selection. Keep only a matched pair.
	if !committed && len(a.Next) > 0 {
		complete := true
		for i, name := range s.entries() {
			expected := a.Next["setup-agent.exe"]
			if i == 1 {
				expected = a.Next["setup-gui.exe"]
			}
			actual, err := imageHash(filepath.Join(s.root, name))
			if err != nil || !hexID.MatchString(expected) || actual != expected {
				complete = false
			}
		}
		if complete {
			if e == nil {
				held, err := s.verify(current.Current)
				if err != nil {
					return err
				}
				held.close()
				committed = true
			} else if os.IsNotExist(e) {
				st, err := s.read("staged.dat")
				if err == nil && st.Current == v && valid(st.Previous) {
					current = selection{Current: st.Previous, Retired: []version{st.Current}}
					if err = s.publish(current); err != nil {
						return err
					}
					committed = true
				}
			}
			if committed {
				s.reconcile(current)
			}
		}
	}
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
