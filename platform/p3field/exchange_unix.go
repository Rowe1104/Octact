//go:build octact_native && octact_ice_lab && (darwin || linux)

package p3field

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// NewExchange never adopts an existing directory or shares node state.
func (Host) NewExchange() (string, error) {
	exe, err := os.Executable()
	if err != nil || os.Geteuid() == 0 || !filepath.IsAbs(exe) {
		return "", os.ErrPermission
	}
	return os.MkdirTemp(filepath.Dir(exe), "P3-Exchange-")
}

func (Host) OpenIncoming(root *os.Root, name string) (*os.File, error) {
	// Do not block on a FIFO substituted between inspection and open.
	return root.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
}
