package setup

import (
	"bytes"
	"crypto/sha256"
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

// The previous exporter used no ownership manifest. Only the exact
// published bytes are evidence that this is the unedited v0.3.0 skill.
const legacySkill = "octact-gui-control"
const legacyDigest = "4a77c5d918b690f74b4ce25dcfe7349d9e94dcb5114ebbbdcee576b59bcc7024"

// Only exact published or preview guides may be upgraded or removed.
func managedPrevious(name string, data []byte) bool {
	if name == "octact-lan-status" {
		digest := fmt.Sprintf("%x", sha256.Sum256(data))
		return digest == "ebd3aea443ead90385f042a8d1a4044342424b142443ae04bec780634f494744" || // 4f1f0130
			digest == "fb381b01fabcbdf4e649ed06ba26b3e3f3c3c3161fdd28b8054782035e8bc73b" // 1810831e
	}
	if name != "octact-computer-use" {
		return false
	}
	switch fmt.Sprintf("%x", sha256.Sum256(data)) {
	case "a93d90d263894cc38d4e1d01595bdd5bf6802436b91d70f1c1367fcc9c110497", // v0.4.0
		"46d2d8bbf6c0d9ad8ad151cb0b6521da0f68336e2319388788229a695b6aed47", // 8bb90309
		"b2a4f214fb676950494ac65168bd70d5916150771252f233315ed0fe29937d6f", // 0705f75a
		"db4c1555b1502ad3385af68a1ea73c86f6eb84d5dec70a7e89be03f4c7503198", // 5719c08e
		"6a35ce7ffe0a60dc8d489597d464633abe937b78801f4d885e44b4f9c2f74096", // 5834da52
		"3677ad9d19d684076cd7ff268254405ce47e19d86ffa6027b76227d30597e896", // da1b711e
		"345e72c4047d0ffe9667ec2302c32d7175a232f1e614221cfabf4cb4ada90d62", // 7850171a
		"c8af6eebd9360a14f1bffd9ccce0a9e8728d9b05b45abe05b8c5a451d6edad7b", // 350580bd
		"b6d4bff02bae7cdfc2d7945d879b705a758e273cfd5586c261872c64b04e85d1", // b4ecf137
		"94a372ca46fea721c11b8efac9d8a2147568dfac9e12764d505adeacefe272d6", // 1bb7e94
		"d898c2e4b3b37c1e2ca952b27b8277bab15ef4d28a111770f0ffe810ac1b077b", // 791c1a9
		"fc1aaf67b8ca6699474afca004a3b7c176a028a9fb468adab4c212197549f5da", // 1172b836
		"74ae3974a90bf3bb073998458c1ee59cdc043fdc5d35b2a541b2d614db99b839": // 65c37a21
		return true
	}
	return false
}

func managedLegacy(data []byte) bool {
	return fmt.Sprintf("%x", sha256.Sum256(data)) == legacyDigest
}

// Never remove a directory recursively. Recheck the file immediately
// before removal and leave adjacent files and backups alone.
func removeSkill(path string, expected []byte) error {
	current, err := read(path)
	if err != nil {
		return err
	}
	if current == nil {
		return nil
	}
	if !bytes.Equal(expected, current) {
		return fmt.Errorf("skill changed during setup: %s", path)
	}
	if err = os.Remove(path); err != nil {
		return err
	}
	folder := filepath.Dir(path)
	if entries, e := os.ReadDir(folder); e == nil && len(entries) == 0 {
		return os.Remove(folder)
	}
	return nil
}

func (m Manager) guides() []skills.Skill {
	if m.statusOnly {
		return skills.StatusOnly()
	}
	return skills.All()
}

func (m Manager) writeSkills(dir string, remove bool, r *Result) error {
	var preserved error
	for _, s := range m.guides() {
		path := filepath.Join(dir, s.Name, "SKILL.md")
		old, err := read(path)
		if err != nil {
			return err
		}
		if old != nil && string(old) != s.Content && !managedPrevious(s.Name, old) {
			preserved = errors.Join(preserved, fmt.Errorf("preserved modified skill %s", path))
			continue
		}
		if remove && old != nil {
			if err = removeSkill(path, old); err != nil {
				return err
			}
		} else if !remove && string(old) != s.Content {
			if _, err = replace(path, old, []byte(s.Content)); err != nil {
				return err
			}
			r.SkillsWritten++
		}
	}
	// A conflicting destination must never cost the user their old copy.
	if m.statusOnly || preserved != nil && !remove {
		return preserved
	}
	path := filepath.Join(dir, legacySkill, "SKILL.md")
	old, err := read(path)
	if err != nil {
		return err
	}
	if managedLegacy(old) {
		if err = removeSkill(path, old); err != nil {
			return err
		}
	}
	return preserved
}
