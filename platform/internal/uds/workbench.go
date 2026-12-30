//go:build linux

package uds

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"octact/core/ports"
)

// Surface drives the lightweight Python desktop workbench over private inherited pipes.
type Surface struct {
	frame        *ports.WindowState
	tray, force  atomic.Bool
	revealCancel atomic.Pointer[context.CancelFunc]
	Exe, Dir     string
	Args         []string
	writeMu      sync.Mutex
	stdin        *os.File
	lifetime     context.Context
}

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
		if strings.HasPrefix(key, "WEBKIT_") || strings.HasPrefix(key, "DYLD_") || strings.HasPrefix(key, "LD_") || strings.HasPrefix(key, "GTK_") || key == "GI_TYPELIB_PATH" || key == "GIO_EXTRA_MODULES" {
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
	context.AfterFunc(ctx, func() { _ = proc.Kill(); write.Close(); read.Close() })
	return write, read, proc, nil
}

func send(f *os.File, b []byte) error {
	_, e := fmt.Fprintln(f, base64.StdEncoding.EncodeToString(b))
	return e
}

func (s *Surface) Configure(state *ports.WindowState) { s.frame = state }
func (s *Surface) Run(ctx context.Context, html []byte, receive func(string)) error {
	life, end := context.WithCancel(context.WithoutCancel(ctx))
	defer end()
	w, r, p, e := s.start(life, "view")
	if e != nil {
		return e
	}
	defer r.Close()
	defer func() {
		s.writeMu.Lock()
		s.stdin = nil
		s.writeMu.Unlock()
		_ = w.Close()
	}()
	s.writeMu.Lock()
	s.stdin = w
	s.writeMu.Unlock()
	s.lifetime = ctx
	if s.frame == nil {
		s.frame = &ports.WindowState{Width: 1200, Height: 820}
	}
	// A stalled helper must not keep the initial HTML pipe write alive on shutdown.
	stopStartup := context.AfterFunc(ctx, end)
	frame, _ := json.Marshal(struct {
		*ports.WindowState
		Version string `json:"Version,omitempty"`
	}{s.frame, s.frame.Version})
	if e = s.write(frame); e == nil {
		e = s.write(html)
	}
	if e != nil {
		_ = p.Kill()
		_, _ = p.Wait()
		return e
	}
	stopStartup()
	// Allow GTK to unregister the status item and return placement first.
	stop := context.AfterFunc(ctx, func() {
		timer := time.AfterFunc(2*time.Second, end)
		defer timer.Stop()
		s.ForceQuit()
		<-life.Done()
	})
	defer stop()
	scan := bufio.NewScanner(r)
	scan.Buffer(nil, 256<<10)
	for scan.Scan() {
		switch scan.Text() {
		case "tray:on", "tray:off":
			s.tray.Store(scan.Text() == "tray:on")
			s.Deliver("window:" + scan.Text())
			continue
		case "closing", "exit":
			if scan.Text() == "closing" && !s.force.Load() && s.TraySupported() && s.frame.CloseToTray != nil && s.frame.CloseToTray() {
				s.Window("hide")
			} else if !s.force.Load() && s.frame.Active != nil && s.frame.Active() > 0 {
				s.Window("confirm")
			} else {
				s.ForceQuit()
			}
			continue
		}
		if raw, ok := strings.CutPrefix(scan.Text(), "closed:"); ok {
			var next ports.WindowState
			if err := json.Unmarshal([]byte(raw), &next); err != nil || !next.Valid() {
				break
			}
			timer := time.AfterFunc(2*time.Second, func() { _ = p.Kill() })
			state, err := p.Wait()
			if !timer.Stop() || err != nil || !state.Success() {
				return errors.New("ERR_UNAVAILABLE · WebKit shutdown")
			}
			// Only commit placement after the helper exits successfully.
			s.frame.Width, s.frame.Height, s.frame.Maximized = next.Width, next.Height, next.Maximized
			return nil
		}
		b, e := base64.StdEncoding.DecodeString(scan.Text())
		if e != nil || len(b) > 16<<20 {
			break
		}
		receive(string(b))
	}
	_ = p.Kill()
	_, _ = p.Wait()
	return errors.New("ERR_UNAVAILABLE · WebKit")
}

func (s *Surface) ForceQuit() {
	if !s.force.Swap(true) {
		s.Window("quit")
	}
}
func (s *Surface) TraySupported() bool { return s.tray.Load() }
func (s *Surface) SetInbound(peers, sessions int) {
	s.Window(fmt.Sprintf("inbound:%d:%d", peers, sessions))
}
func (s *Surface) write(b []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.stdin == nil {
		return os.ErrClosed
	}
	return send(s.stdin, b)
}
func (s *Surface) Window(action string) { _ = s.write([]byte("window:" + action)) }
func (s *Surface) Deliver(value string) { _ = s.write([]byte(value)) }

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
		_, _ = proc.Wait()
		return "", false
	}
	scan := bufio.NewScanner(r)
	if kind == "reveal" {
		abort := context.AfterFunc(ctx, end)
		ok := scan.Scan() && scan.Text() == "shown" && abort()
		if !ok {
			end()
		}
		go func() { _, _ = proc.Wait(); end() }()
		return "", ok
	}
	defer end()
	ok := scan.Scan() && strings.HasPrefix(scan.Text(), "ok:")
	v, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(scan.Text(), "ok:"))
	state, err := proc.Wait()
	return string(v), ok && e == nil && err == nil && state.Success() && ctx.Err() == nil
}
