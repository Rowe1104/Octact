//go:build arm64 && !ios

// Experimental foreground CLI. This entry point has no desktop or updater.
package main

import (
	"context"
	"errors"
	"os"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
	"octact/core/app"
	"octact/core/ports"
)

type platform struct {
	listen string // process-only override, never persisted
}

var _ ports.Host = platform{}
var _ ports.LANOnly = platform{}

func main() {
	h := platform{}
	args := os.Args[1:]
	if len(args) >= 3 && args[0] == "serve" && args[1] == "--listen" && args[2] != "" {
		h.listen = args[2]
		args = append(args[:1], args[3:]...)
	}
	os.Exit(app.Run(h, args, os.Stdout, os.Stderr))
}

func (platform) Target() (string, string)     { return runtime.GOOS, runtime.GOARCH }
func (platform) StatusOnly() bool             { return true }
func (platform) Desktop() string              { return "headless" }
func (platform) TerminationSignal() os.Signal { return syscall.SIGTERM }
func (platform) InstanceBusy(err error) bool  { return errors.Is(err, unix.EWOULDBLOCK) }

func (platform) Overview(dir string) (memory, available, disk, free uint64, err error) {
	memory, err = unix.SysctlUint64("hw.memsize")
	if err != nil {
		return
	}
	// Report a conservative lower bound, excluding purgeable and inactive pages.
	pages, err := unix.SysctlUint32("vm.page_free_count")
	if err != nil {
		return
	}
	available = uint64(pages) * uint64(os.Getpagesize())
	var stat unix.Statfs_t
	if err = unix.Statfs(dir, &stat); err != nil {
		return
	}
	disk = stat.Blocks * uint64(stat.Bsize)
	free = stat.Bavail * uint64(stat.Bsize)
	return
}

// The host contract also covers full nodes. Fail closed even if a caller
// bypasses the status-only method catalog.
var errUnavailable = errors.New("ERR_UNAVAILABLE")

func (platform) Exec(context.Context, ports.ExecRequest) (ports.ExecResult, error) {
	return ports.ExecResult{}, errUnavailable
}
func (platform) StartProcess(ports.ProcessRequest) (ports.ManagedProcess, error) {
	return nil, errUnavailable
}
func (platform) ListOSProcesses(string) ([]ports.OSProcess, error)  { return nil, errUnavailable }
func (platform) KillOSProcess(int, bool) error                      { return errUnavailable }
func (platform) OpenPTY(ports.PTYRequest) (ports.PTYSession, error) { return nil, errUnavailable }
