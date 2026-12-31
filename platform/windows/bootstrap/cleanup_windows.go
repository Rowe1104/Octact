package main

import (
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func cleanupName(v version) string { return "cleanup-" + v.ID + ".dat" }

// Called under switch.lock only for versions named by authenticated setup
// state. The cleanup record is never an authority for launch or rollback.
func (s store) cleanup(v version, remove bool) error {
	if !valid(v) || !safe(s.path("versions"), true) {
		return invalid
	}
	name := cleanupName(v)
	journal, err := s.read(name)
	resume := err == nil
	if resume {
		if journal.Current != v {
			return invalid
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	if !exists(s.dir(v)) {
		if resume && remove {
			return os.Remove(s.path(name))
		}
		return nil
	}
	if !resume {
		journal.Current = v
		journal.Cleanup, err = s.inventoryBytes(v)
		if err != nil {
			return err
		}
	}
	m, id, err := s.decode(journal.Cleanup)
	if err != nil || id != v {
		return invalid
	}
	// Check the entire remaining tree before deleting anything. Only a durable
	// record of a complete, verified tree authorizes missing members.
	members := append(m.Files, memberInfo{inventory, int64(len(journal.Cleanup)), v.ID})
	files := make(map[string]memberInfo)
	dirs := map[string]bool{".": true}
	for _, member := range members {
		path := filepath.FromSlash(member.Path)
		files[path] = member
		for d := filepath.Dir(path); d != "."; d = filepath.Dir(d) {
			dirs[d] = true
		}
	}
	var parents, held pins
	defer func() { held.close(); parents.close() }()
	err = filepath.WalkDir(s.dir(v), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(s.dir(v), path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if !dirs[rel] {
				return invalid
			}
			// Deny directory rename while walking its descendants.
			h, err := windows.CreateFile(wide(path), windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
			if err != nil {
				return err
			}
			parents = append(parents, os.NewFile(uintptr(h), path))
			if !safe(path, true) {
				return invalid
			}
			return nil
		}
		item, ok := files[rel]
		if !ok {
			return invalid
		}
		f, err := openMember(path, item.Size, item.SHA256, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE, 0)
		if err != nil {
			return err
		}
		held = append(held, f)
		delete(files, rel)
		return nil
	})
	if err != nil {
		return err
	}
	if !resume && len(files) != 0 {
		return invalid
	}
	if !remove {
		return nil
	}
	if !resume {
		if err := s.write(name, journal); err != nil {
			return err
		}
	}
	// Mark the exact handles we hashed. Never reopen a member by name to
	// delete it, or recursively remove a directory that may have new contents.
	disposition := byte(1)
	for _, f := range held {
		if err := windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileDispositionInfo, &disposition, 1); err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	held = nil
	for len(parents) > 0 {
		d := parents[len(parents)-1]
		parents = parents[:len(parents)-1]
		if err := d.Close(); err != nil {
			return err
		}
		if err := windows.RemoveDirectory(wide(d.Name())); err != nil {
			return err
		}
	}
	return os.Remove(s.path(name))
}
