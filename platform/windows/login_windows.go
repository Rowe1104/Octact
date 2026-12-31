package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows/registry"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const approvalKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
const loginValue = "Octact"

// Resolve the stable GUI launcher from the per-user installation, never
// from PATH, a versioned payload location or the command-line executable.
func loginCommand() (string, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Uninstall\Octact.desktop.`+runtime.GOARCH+"_is1", registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", errors.ErrUnsupported
	}
	if err != nil {
		return "", err
	}
	defer key.Close()
	dir, _, err := key.GetStringValue("Inno Setup: App Path")
	if err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return installedCommand(dir, exe)
}

func installedCommand(dir, exe string) (string, error) {
	exe = (platform{}).ClientExecutable(exe)
	if !filepath.IsAbs(dir) || !strings.EqualFold(filepath.Dir(exe), filepath.Clean(dir)) || strings.ContainsAny(dir, "\x00\r\n\"") {
		return "", errors.ErrUnsupported
	}
	gui := filepath.Join(dir, "Octact.exe")
	info, err := os.Lstat(gui)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.ErrUnsupported
	}
	cmd := "\"" + gui + "\" --autostart"
	if len(utf16.Encode([]rune(cmd))) >= 260 {
		return "", errors.ErrUnsupported
	}
	return cmd, nil
}

func approved(data []byte) error {
	if len(data) < 4 || data[1] != 0 || data[2] != 0 || data[3] != 0 {
		return os.ErrInvalid
	}
	switch data[0] {
	case 2, 6:
		return nil
	case 3, 7:
		return os.ErrPermission
	default:
		return os.ErrInvalid
	}
}

func startupApproval() error {
	key, err := registry.OpenKey(registry.CURRENT_USER, approvalKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer key.Close()
	data, _, err := key.GetBinaryValue(loginValue)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return approved(data)
}

// Never overwrite another program's value or override Task Manager's veto.
func loginState(change *bool) (bool, error) {
	cmd, err := loginCommand()
	if err != nil {
		return false, err
	}
	access := uint32(registry.QUERY_VALUE)
	if change != nil {
		access |= registry.SET_VALUE
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, runKey, access)
	if errors.Is(err, registry.ErrNotExist) {
		if change == nil || !*change {
			return false, startupApproval()
		}
		if err = startupApproval(); err != nil {
			return false, err
		}
		key, _, err = registry.CreateKey(registry.CURRENT_USER, runKey, access)
	}
	if err != nil {
		return false, err
	}
	defer key.Close()
	old, typ, err := key.GetStringValue(loginValue)
	exists := !errors.Is(err, registry.ErrNotExist)
	if exists {
		if err != nil {
			return false, err
		}
		if typ != registry.SZ || !strings.EqualFold(old, cmd) {
			return false, os.ErrInvalid
		}
	}
	if change != nil && !*change {
		if exists {
			err = key.DeleteValue(loginValue)
		} else {
			err = nil
		}
		return false, err
	}
	if err = startupApproval(); err != nil {
		return false, err
	}
	if change != nil && !exists {
		return true, key.SetStringValue(loginValue, cmd)
	}
	return exists, nil
}

func (platform) LoginEnabled() (bool, error)      { return loginState(nil) }
func (platform) SetLoginEnabled(value bool) error { _, err := loginState(&value); return err }
