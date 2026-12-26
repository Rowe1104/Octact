package ports

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var ErrProgram = errors.New("program denied")
var ErrIsolation = errors.New("execution isolation unavailable")

// Command is built only by the trusted provider. The platform must supply
// a separate restricted execution identity, never fall back to service
// credentials, and call BeforeStart after pinning, just before dispatch.
type Command struct {
	Argv           []string
	Dir            string
	DirID          Identity // zero only for a locally provisioned private default
	Env            []string
	CmdScript      bool
	BeforeStart    func() error
	Stdout, Stderr io.Writer
}

type Executor interface {
	Execute(context.Context, Command) (int64, error)
}

// PinnedPaths holds every component while the platform verifies and starts
// the image. Names are absolute and already matched against local policy.
type PinnedPaths struct {
	Program, Directory Handle
	chain              []Handle
}

func (p *PinnedPaths) Close() {
	for i := len(p.chain) - 1; i >= 0; i-- {
		p.chain[i].Close()
	}
}

func (c Command) Pin(fs FileSystem) (*PinnedPaths, error) {
	if len(c.Argv) == 0 || c.BeforeStart == nil || c.Stdout == nil || c.Stderr == nil || c.Env == nil {
		return nil, ErrProgram
	}
	for _, v := range c.Env {
		if v != "LANG=C.UTF-8" && v != "LC_ALL=C.UTF-8" {
			return nil, ErrProgram
		}
	}
	p := new(PinnedPaths)
	walk := func(path string) (Handle, error) {
		path = filepath.ToSlash(path)
		vol := filepath.VolumeName(path)
		if !filepath.IsAbs(path) || len(vol) > 2 || len(path) <= len(vol)+1 {
			return nil, ErrProgram
		}
		h, err := fs.Volume(strings.ToUpper(vol) + "/")
		if err != nil {
			return nil, err
		}
		p.chain = append(p.chain, h)
		for part := range strings.SplitSeq(path[len(vol)+1:], "/") {
			if part == "" || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.ContainsAny(part, "\\:\x00") {
				return nil, ErrProgram
			}
			h, err = h.Child(part)
			if err != nil {
				return nil, err
			}
			p.chain = append(p.chain, h)
		}
		return h, nil
	}
	var err error
	p.Program, err = walk(c.Argv[0])
	if err != nil || p.Program.ID().Directory {
		p.Close()
		return nil, ErrProgram
	}
	p.Directory, err = walk(c.Dir)
	if err != nil || !p.Directory.ID().Directory || c.DirID != (Identity{}) && c.DirID != p.Directory.ID() {
		p.Close()
		return nil, ErrProgram
	}
	return p, nil
}

// Capture shares only the portable pipe lifecycle. Run owns the process
// group/job and must tear it down before returning, even on normal exit.
func (c Command) Capture(ctx context.Context, run func(files []*os.File) (int64, error)) (int64, error) {
	in, err := os.Open(os.DevNull)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, w, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	stderr, e, err := os.Pipe()
	if err != nil {
		out.Close()
		w.Close()
		return 0, err
	}
	var wg sync.WaitGroup
	var a, b error
	wg.Go(func() { defer out.Close(); _, a = io.Copy(c.Stdout, out) })
	wg.Go(func() { defer stderr.Close(); _, b = io.Copy(c.Stderr, stderr) })
	code, err := run([]*os.File{in, w, e})
	w.Close()
	e.Close()
	// An escaped or duplicated writer must never keep the helper alive
	// indefinitely. A forced close is a failure, even on leader exit 0.
	closeReaders := func() { out.Close(); stderr.Close() }
	if err != nil {
		closeReaders()
	}
	stop := context.AfterFunc(ctx, closeReaders)
	timer := time.AfterFunc(5*time.Second, closeReaders)
	wg.Wait()
	timer.Stop()
	stop()
	return code, errors.Join(err, a, b)
}
