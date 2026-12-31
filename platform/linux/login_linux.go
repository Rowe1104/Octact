package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"octact/core/ports"
)

const installDir = "/usr/lib/octact-desktop"
const loginPrefix = "[Desktop Entry]\nType=Application\nName=Octact\nX-Octact-Login=true\n"

var loginName = regexp.MustCompile("^login-[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")

type loginEntry struct{ file, command string }

func installedEntry() (loginEntry, error) {
	exe, err := os.Executable()
	if err != nil || exe != installDir+"/octact" {
		return loginEntry{}, errors.ErrUnsupported
	}
	config, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(config) {
		return loginEntry{}, os.ErrInvalid
	}
	return entryAt(config, installDir)
}

func entryAt(config, dir string) (loginEntry, error) {
	// The package owns the random symlink. Removing it invalidates TryExec
	// even if the user reinstalls the same version to the same location.
	name, err := os.Readlink(filepath.Join(dir, "login"))
	if err != nil || !loginName.MatchString(name) {
		return loginEntry{}, errors.ErrUnsupported
	}
	command := filepath.Join(dir, name)
	if target, err := os.Readlink(command); err != nil || target != "octact" {
		return loginEntry{}, errors.ErrUnsupported
	}
	return loginEntry{filepath.Join(config, "autostart", "Octact.desktop"), command}, nil
}

func (e loginEntry) content() string {
	return loginPrefix + "TryExec=" + e.command + "\nExec=" + e.command + " desktop --autostart\nTerminal=false\n"
}

func (e loginEntry) enabled() (bool, error) {
	st, err := os.Lstat(e.file)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !st.Mode().IsRegular() || st.Size() > 4096 {
		return false, os.ErrInvalid
	}
	b, err := os.ReadFile(e.file)
	if err != nil {
		return false, err
	}
	data := string(b)
	if !strings.HasPrefix(data, loginPrefix) {
		return false, os.ErrInvalid
	}
	if data == e.content() {
		return true, nil
	}
	// A disabled or previous-install entry may be replaced only on an
	// explicit user action. Never rewrite it at startup.
	if strings.Contains(data, "\nHidden=true\n") || strings.Contains(data, "\nX-GNOME-Autostart-enabled=false\n") {
		return false, nil
	}
	for _, line := range strings.Split(data, "\n") {
		if cmd, ok := strings.CutPrefix(line, "TryExec="); ok && filepath.Dir(cmd) == filepath.Dir(e.command) && loginName.MatchString(filepath.Base(cmd)) && cmd != e.command {
			return false, nil
		}
	}
	return false, os.ErrInvalid
}

func (e loginEntry) set(on bool) error {
	if _, err := e.enabled(); err != nil {
		return err
	}
	if !on {
		err := os.Remove(e.file)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(filepath.Dir(e.file), 0700); err != nil {
		return err
	}
	return ports.SaveState(platform{}, e.file, []byte(e.content()))
}

func (platform) LoginEnabled() (bool, error) {
	e, err := installedEntry()
	if err != nil {
		return false, err
	}
	return e.enabled()
}
func (platform) SetLoginEnabled(value bool) error {
	e, err := installedEntry()
	if err != nil {
		return err
	}
	return e.set(value)
}
