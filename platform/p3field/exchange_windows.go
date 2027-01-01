//go:build octact_native && octact_ice_lab

package p3field

import (
	"os"
	"path/filepath"
)

func (Host) NewExchange() (string, error) {
	exe, err := os.Executable()
	if err != nil || preflight(exe) != "" {
		return "", os.ErrPermission
	}
	dir, err := newPrivateTemp(filepath.Dir(exe), "P3-Exchange-")
	if err != nil {
		return "", err
	}
	if err = verify(dir, true, true); err != nil {
		os.Remove(dir)
		return "", err
	}
	return dir, nil
}

func (Host) OpenIncoming(root *os.Root, name string) (*os.File, error) {
	return root.Open(name)
}
