package setup

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"octact/skills"
)

// Reject links, junctions and other non-directory components, including
// redirects inside an existing skill tree.
func checkDir(dir string) error {
	if !filepath.IsAbs(dir) {
		return ErrParams
	}
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		st, err := os.Lstat(dir)
		if err == nil && !st.IsDir() {
			return fmt.Errorf("unsafe setup directory %s", dir)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		dir = parent
	}
}

func read(path string) ([]byte, error) {
	if err := checkDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > 16<<20 {
		return nil, fmt.Errorf("unsafe or oversized file %s", path)
	}
	return os.ReadFile(path)
}

func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := checkDir(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".octact-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	n, err := f.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func replace(path string, old, next []byte) (string, error) {
	current, err := read(path)
	if err != nil {
		return "", err
	}
	if (current == nil) != (old == nil) || !bytes.Equal(current, old) {
		return "", fmt.Errorf("configuration changed during setup: %s", path)
	}
	if bytes.Equal(current, next) {
		return "", nil
	}
	backup := ""
	if old != nil {
		// Keep prior backups intact even after a later update or removal.
		backup = path + ".bak"
		for n := 1; ; n++ {
			_, err := os.Lstat(backup)
			if errors.Is(err, os.ErrNotExist) {
				break
			}
			if err != nil {
				return "", err
			}
			backup = fmt.Sprintf("%s.%d.bak", path, n)
		}
		if err := atomicWrite(backup, old); err != nil {
			return "", err
		}
	}
	return backup, atomicWrite(path, next)
}

func writeSkills(dir string, remove bool, r *Result) error {
	var preserved error
	for _, s := range skills.All() {
		folder := filepath.Join(dir, s.Name)
		path := filepath.Join(folder, "SKILL.md")
		old, err := read(path)
		if err != nil {
			return err
		}
		if remove {
			if old == nil {
				continue
			}
			if string(old) != s.Content {
				preserved = errors.Join(preserved, fmt.Errorf("preserved modified skill %s", path))
				continue
			}
			if err = os.Remove(path); err != nil {
				return err
			}
			// A user may have added files. Only remove the now-empty directory.
			if entries, e := os.ReadDir(folder); e == nil && len(entries) == 0 {
				if err = os.Remove(folder); err != nil {
					return err
				}
			}
		} else if string(old) != s.Content {
			if _, err = replace(path, old, []byte(s.Content)); err != nil {
				return err
			}
			r.SkillsWritten++
		}
	}
	return preserved
}
