package ports

import (
	"context"
	"net/url"
)

// UpdateProxy reads the current user's system settings after environment
// proxy and bypass rules have been considered. nil means direct.
type UpdateProxy interface {
	UpdateProxy(context.Context, *url.URL) (*url.URL, error)
}

// WindowsInstaller must pin the verified file against replacement until launch.
type WindowsInstaller interface {
	LaunchWindowsInstaller(path, sha256 string) error
}

// UpdateOpener delegates a validated local directory or official release URL
// to the OS. The renderer never supplies the target.
type UpdateOpener interface{ OpenUpdateTarget(target string) error }
