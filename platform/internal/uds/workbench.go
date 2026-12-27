//go:build linux || darwin

package uds

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"octact/core/ports"
)

// Surface commands and native results travel on private inherited pipes.
// The secret panel and bar run separately from the WebKit process.
type Surface struct {
	revealCancel atomic.Pointer[context.CancelFunc]
	Exe, Dir     string
	Args         []string
	stdin        *os.File
	lifetime     context.Context
	Restricted   bool
}

func (s *Surface) OutboundOnly() bool { return s.Restricted }

func (s *Surface) start(ctx context.Context, mode string) (*os.File, *os.File, *os.Process, error) {
	in, write, e := os.Pipe()
	if e != nil {
		return nil, nil, nil, e
	}
	defer in.Close()
	read, out, e := os.Pipe()
	if e != nil {
		write.Close()
		return nil, nil, nil, e
	}
	defer out.Close()
	args := append([]string{s.Exe}, s.Args...)
	var env []string
	for _, pair := range os.Environ() {
		key, _, _ := strings.Cut(pair, "=")
		if strings.HasPrefix(key, "WEBKIT_") || strings.HasPrefix(key, "DYLD_") || strings.HasPrefix(key, "LD_") || strings.HasPrefix(key, "GTK_") || key == "GI_TYPELIB_PATH" || key == "GIO_EXTRA_MODULES" || key == "OCTACT_KEY_FILE" {
			continue
		}
		env = append(env, pair)
	}
	proc, e := os.StartProcess(s.Exe, append(args, mode), &os.ProcAttr{Files: []*os.File{in, out, os.Stderr}, Env: env, Dir: "/"})
	if e != nil {
		write.Close()
		read.Close()
		return nil, nil, nil, e
	}
	context.AfterFunc(ctx, func() { proc.Kill(); write.Close(); read.Close() })
	return write, read, proc, nil
}

func send(f *os.File, b []byte) error {
	_, e := fmt.Fprintln(f, base64.StdEncoding.EncodeToString(b))
	return e
}

func (s *Surface) Run(ctx context.Context, html []byte, receive func(string)) error {
	w, r, p, e := s.start(ctx, "view")
	if e != nil {
		return e
	}
	defer r.Close()
	defer w.Close()
	s.stdin = w
	s.lifetime = ctx
	if e = send(w, html); e != nil {
		p.Kill()
		p.Wait()
		return e
	}
	scan := bufio.NewScanner(r)
	scan.Buffer(nil, 96<<10)
	for scan.Scan() {
		if scan.Text() == "closed" {
			// A close notification precedes native teardown. Keep stdin open
			// until exit and never accept a crash as an orderly shutdown.
			timer := time.AfterFunc(5*time.Second, func() { p.Kill() })
			state, err := p.Wait()
			if !timer.Stop() || err != nil || !state.Success() {
				return errors.New("ERR_UNAVAILABLE · WebKit shutdown")
			}
			return nil
		}
		b, e := base64.StdEncoding.DecodeString(scan.Text())
		if e != nil || len(b) > 65537 {
			break
		}
		receive(string(b))
	}
	p.Kill()
	p.Wait()
	return errors.New("ERR_UNAVAILABLE · WebKit")
}

func (s *Surface) Window(action string) { _ = send(s.stdin, []byte("window:"+action)) }
func (s *Surface) Deliver(value string) { _ = send(s.stdin, []byte(value)) }
func (s *Surface) Prompt(ctx context.Context, kind, label string) (string, bool) {
	if kind == "dismiss" || kind == "reveal" {
		if old := s.revealCancel.Swap(nil); old != nil {
			(*old)()
		}
		if kind == "dismiss" {
			return "", true
		}
	}
	lifetime := ctx
	if kind == "reveal" {
		lifetime = s.lifetime
	}
	c, end := context.WithTimeout(lifetime, 5*time.Minute)
	if kind == "reveal" {
		s.revealCancel.Store(&end)
	}
	w, r, proc, e := s.start(c, kind)
	if e != nil {
		end()
		return "", false
	}
	defer w.Close()
	defer r.Close()
	if e = send(w, []byte(label)); e != nil {
		end()
		proc.Wait()
		return "", false
	}
	scan := bufio.NewScanner(r)
	if kind == "reveal" {
		abort := context.AfterFunc(ctx, end)
		ok := scan.Scan() && scan.Text() == "shown" && abort()
		if !ok {
			end()
		}
		go func() { proc.Wait(); end() }()
		return "", ok
	}
	defer end()
	ok := scan.Scan() && strings.HasPrefix(scan.Text(), "ok:")
	v, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(scan.Text(), "ok:"))
	state, err := proc.Wait()
	return string(v), ok && e == nil && err == nil && state.Success() && ctx.Err() == nil
}

func (s *Surface) OpenBar(ctx context.Context) (func(string) error, <-chan string, error) {
	w, r, proc, e := s.start(ctx, "bar")
	if e != nil {
		return nil, nil, e
	}
	events := make(chan string)
	go func() {
		defer close(events)
		defer r.Close()
		defer proc.Wait()
		defer w.Close()
		scan := bufio.NewScanner(r)
		for scan.Scan() {
			select {
			case events <- scan.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	return func(text string) error { return send(w, []byte(text)) }, events, nil
}

// Mint the separate 0600 master key only on a new desktop installation.
// Missing keys on installed instances are never regenerated.
func Provision(h ports.Host, dir string) error {
	if os.Getenv("OCTACT_KEY_FILE") != "" {
		return nil
	}
	if !filepath.IsAbs(dir) || filepath.Dir(dir) == dir {
		return os.ErrInvalid
	}
	keys := filepath.Join(filepath.Dir(dir), ".octact-keys")
	if e := h.Secure(keys); e != nil {
		return e
	}
	key := filepath.Join(keys, fmt.Sprintf("%x", sha256.Sum256([]byte(dir))))
	if _, e := os.Lstat(key); os.IsNotExist(e) {
		if _, e = os.Lstat(filepath.Join(dir, "installed")); !os.IsNotExist(e) {
			return os.ErrPermission
		}
		f, e := os.OpenFile(key, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		var secret [32]byte
		rand.Read(secret[:])
		_, e = f.Write(secret[:])
		clear(secret[:])
		if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
			return e
		}
	}
	if h.CheckFile(key) != nil {
		return os.ErrPermission
	}
	return os.Setenv("OCTACT_KEY_FILE", key)
}

type verifier struct {
	pid   int
	image os.FileInfo
}

func (v verifier) VerifyIndicatorPeer(p ports.PeerIdentity, c ports.IndicatorCreds) error {
	info, e := os.Stat(c.ExpectedBinary)
	if e != nil || !os.SameFile(info, v.image) || !p.Verified || p.PID != v.pid || p.PID != c.PID || c.Generation != 1 {
		return os.ErrPermission
	}
	return nil
}

func (s *Surface) StartIndicator(ctx context.Context, id string) (ports.IndicatorCreds, ports.NativeIndicatorVerifier, <-chan struct{}, error) {
	var c ports.IndicatorCreds
	if s == nil || s.Restricted {
		return c, nil, nil, os.ErrPermission
	}
	exe, e := os.Executable()
	if e != nil {
		return c, nil, nil, e
	}
	image, e := os.Stat(exe)
	if e != nil {
		return c, nil, nil, e
	}
	in, w, e := os.Pipe()
	if e != nil {
		return c, nil, nil, e
	}
	defer in.Close()
	defer w.Close()
	proc, e := os.StartProcess(exe, []string{exe, "indicator-host"}, &os.ProcAttr{Files: []*os.File{in, os.Stdout, os.Stderr}})
	if e != nil {
		return c, nil, nil, e
	}
	done := make(chan struct{})
	abort := context.AfterFunc(ctx, func() { proc.Kill() })
	go func() { proc.Wait(); abort(); close(done) }()
	var nonce [32]byte
	rand.Read(nonce[:])
	c = ports.IndicatorCreds{PID: proc.Pid, ExpectedBinary: exe, Instance: id, Generation: 1, LaunchNonce: base64.RawURLEncoding.EncodeToString(nonce[:])}
	if e = json.NewEncoder(w).Encode(map[string]any{"ID": id, "Nonce": c.LaunchNonce, "Parent": os.Getpid(), "Dir": s.Dir}); e != nil {
		proc.Kill()
		return c, nil, nil, e
	}
	return c, verifier{proc.Pid, image}, done, nil
}
