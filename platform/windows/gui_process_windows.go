package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"octact/core/ports"
)

// The trusted daemon owns policy and references. A stalled PrintWindow
// or control message is contained in a killable same-image child.
type desktopProcess struct {
	life     context.Context
	mu       sync.Mutex
	child    *os.Process
	link     guiPipe
	seq      uint32
	failures int
	retry    time.Time
}
type guiPipe struct{ read, write *os.File }
type handshake struct {
	Op         string `json:"op"`
	Version    int    `json:"v"`
	Instance   string `json:"instance"`
	Role       string `json:"role"`
	Generation int    `json:"generation"`
	Nonce      string `json:"nonce"`
}
type nativeCall struct {
	Method  string
	Session string
	Window  ports.Window
	Action  ports.Action
	Block   int
}
type nativeReply struct {
	Session   ports.SessionInfo
	Windows   []ports.Window
	Controls  []ports.Element
	Error     ports.GUIError
	Challenge bool
	Bytes     int
	Hash      [32]byte
}

const noHelper ports.GUIError = "ERR_UNAVAILABLE"

func (p guiPipe) send(seq uint32, v any) bool {
	b, e := json.Marshal(v)
	return e == nil && len(b) <= 1<<20 && p.frame(seq, 1, b)
}
func (p guiPipe) frame(seq uint32, kind byte, b []byte) bool {
	header := binary.BigEndian.AppendUint32(nil, uint32(len(b)))
	header = binary.BigEndian.AppendUint32(append(header, kind), seq)
	_, e := p.write.Write(append(header, b...))
	return e == nil
}
func (p guiPipe) block(seq uint32, kind byte, limit int) ([]byte, bool) {
	var header [9]byte
	if _, e := io.ReadFull(p.read, header[:]); e != nil || header[4] != kind || binary.BigEndian.Uint32(header[5:]) != seq {
		return nil, false
	}
	size := int(binary.BigEndian.Uint32(header[:4]))
	if size > limit || size == 0 && kind != 3 {
		return nil, false
	}
	b := make([]byte, size)
	_, e := io.ReadFull(p.read, b)
	return b, e == nil
}
func (p guiPipe) get(seq uint32, v any) bool {
	b, ok := p.block(seq, 1, 1<<20)
	if !ok || !utf8.Valid(b) || bytes.Contains(b, []byte("\uFFFD")) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}
func sameExecutable(pid int) bool {
	self, path, e := identity(uint32(os.Getpid()))
	if e != nil || self.SessionID == 0 {
		return false
	}
	peer, name, e := identity(uint32(pid))
	if e != nil || peer.SessionID != self.SessionID || peer.AccountID != self.AccountID || !strings.EqualFold(name, path) {
		return false
	}
	a, e := os.Stat(path)
	if e != nil {
		return false
	}
	b, e := os.Stat(name)
	return e == nil && os.SameFile(a, b)
}
func (platform) GUI(ctx context.Context, headless bool) ports.Desktop {
	if headless {
		return nil
	}
	d := &desktopProcess{life: ctx}
	context.AfterFunc(ctx, func() { d.mu.Lock(); defer d.mu.Unlock(); d.stop() })
	return d
}
func (d *desktopProcess) stop() {
	if d.child == nil {
		return
	}
	_ = d.child.Kill()
	d.link.read.Close()
	d.link.write.Close()
	_, _ = d.child.Wait()
	d.child = nil
}
func (d *desktopProcess) start(ctx context.Context) bool {
	path, err := os.Executable()
	if err != nil {
		return false
	}
	in, write, err := os.Pipe()
	if err != nil {
		return false
	}
	defer in.Close()
	read, out, err := os.Pipe()
	if err != nil {
		write.Close()
		return false
	}
	defer out.Close()
	dev, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		read.Close()
		write.Close()
		return false
	}
	defer dev.Close()
	proc, err := os.StartProcess(path, []string{path, "gui-helper"}, &os.ProcAttr{Files: []*os.File{in, out, dev}, Sys: &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}})
	if err != nil {
		read.Close()
		write.Close()
		return false
	}
	// Close duplicate pipe ends before waiting for the child.
	in.Close()
	out.Close()
	d.child = proc
	d.link = guiPipe{read, write}
	d.seq = 0
	stop := context.AfterFunc(ctx, func() { _ = proc.Kill() })
	defer stop()
	if !sameExecutable(proc.Pid) {
		return false
	}
	var entropy [48]byte
	rand.Read(entropy[:])
	boot := handshake{"hello", 1, fmt.Sprintf("%x", entropy[32:]), "daemon", d.failures + 1, base64.RawURLEncoding.EncodeToString(entropy[:32])}
	if !d.link.send(0, boot) {
		return false
	}
	var ack handshake
	boot.Role = "gui"
	return d.link.get(0, &ack) && ack == boot
}

func (d *desktopProcess) call(ctx context.Context, r nativeCall, admit func() error) (out nativeReply, im image.Image, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if ctx.Err() != nil || d.life.Err() != nil || d.failures > 3 || time.Now().Before(d.retry) {
		return out, nil, noHelper
	}
	fail := func() (nativeReply, image.Image, error) {
		d.stop()
		d.retry = time.Now().Add(time.Second << min(d.failures, 2))
		d.failures++
		if ctx.Err() != nil {
			return nativeReply{}, nil, ctx.Err()
		}
		return nativeReply{}, nil, noHelper
	}
	if d.child == nil {
		if r.Method != "session" {
			return out, nil, noHelper
		}
		startup, cancel := context.WithTimeout(ctx, 3*time.Second)
		ok := d.start(startup)
		cancel()
		if !ok {
			return fail()
		}
	}
	proc := d.child
	timeout, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	stop := context.AfterFunc(timeout, func() { _ = proc.Kill() })
	defer stop()
	d.seq++
	if !d.link.send(d.seq, r) {
		return fail()
	}
	for {
		if !d.link.get(d.seq, &out) {
			return fail()
		}
		if !out.Challenge {
			break
		}
		if admit == nil {
			return fail()
		}
		if e := admit(); e != nil {
			d.stop()
			return nativeReply{}, nil, e
		}
		if !d.link.send(d.seq, true) {
			return fail()
		}
		out = nativeReply{}
	}
	if out.Error != "" {
		return out, nil, out.Error
	}
	if r.Method == "gui.capture" {
		w, h := r.Window.Physical.Width, r.Window.Physical.Height
		if w <= 0 || h <= 0 || w*h > 24<<20 || out.Bytes != w*h*4 {
			return fail()
		}
		frame := image.NewRGBA(image.Rect(0, 0, w, h))
		for offset := 0; offset < len(frame.Pix); {
			b, ok := d.link.block(d.seq, 2, min(65536, len(frame.Pix)-offset))
			if !ok {
				return fail()
			}
			offset += copy(frame.Pix[offset:], b)
		}
		if _, ok := d.link.block(d.seq, 3, 0); !ok || sha256.Sum256(frame.Pix) != out.Hash {
			return fail()
		}
		im = frame
	}
	return out, im, nil
}
func guiCode(err error) ports.GUIError {
	if err == nil {
		return ""
	}
	if e, ok := err.(ports.GUIError); ok {
		return e
	}
	if err == context.DeadlineExceeded {
		return "ERR_TIMEOUT"
	}
	if err == context.Canceled {
		return "ERR_CANCELLED"
	}
	return noHelper
}
func (d *desktopProcess) Session(ctx context.Context) (ports.SessionInfo, ports.GUIError) {
	r, _, e := d.call(ctx, nativeCall{Method: "session"}, nil)
	return r.Session, guiCode(e)
}
func (d *desktopProcess) Windows(ctx context.Context, generation string) ([]ports.Window, ports.GUIError) {
	r, _, e := d.call(ctx, nativeCall{Method: "gui.windows", Session: generation}, nil)
	return r.Windows, guiCode(e)
}
func (d *desktopProcess) Controls(ctx context.Context, w ports.Window) ([]ports.Element, ports.GUIError) {
	r, _, e := d.call(ctx, nativeCall{Method: "gui.snapshot", Window: w}, nil)
	return r.Controls, guiCode(e)
}
func (d *desktopProcess) Capture(ctx context.Context, w ports.Window) (image.Image, ports.GUIError) {
	_, im, e := d.call(ctx, nativeCall{Method: "gui.capture", Window: w}, nil)
	return im, guiCode(e)
}
func (d *desktopProcess) OCR(context.Context, ports.Window, *ports.Bounds) ([]ports.Word, ports.GUIError) {
	return nil, noHelper
}
func (d *desktopProcess) Act(ctx context.Context, w ports.Window, a ports.Action, block int, gate func() error) error {
	_, _, e := d.call(ctx, nativeCall{Method: "gui.act", Window: w, Action: a, Block: block}, gate)
	return e
}

func runGUI() error {
	link := guiPipe{os.Stdin, os.Stdout}
	parent := os.Getppid()
	if !sameExecutable(parent) {
		return os.ErrPermission
	}
	handle, e := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(parent))
	if e != nil {
		return e
	}
	go func() { _, _ = syscall.WaitForSingleObject(handle, syscall.INFINITE); os.Exit(30) }()
	var hello handshake
	if !link.get(0, &hello) || hello.Op != "hello" || hello.Role != "daemon" || hello.Version != 1 || !ports.ValidInstanceID(hello.Instance) || hello.Generation < 1 {
		return os.ErrPermission
	}
	if b, err := base64.RawURLEncoding.Strict().DecodeString(hello.Nonce); err != nil || len(b) != 32 {
		return os.ErrPermission
	}
	hello.Role = "gui"
	if !link.send(0, hello) {
		return io.ErrClosedPipe
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g := newNativeGUI(ctx, hello.Instance)
	for seq := uint32(1); seq != 0; seq++ {
		var call nativeCall
		if !link.get(seq, &call) {
			return io.ErrClosedPipe
		}
		var r nativeReply
		var data []byte
		switch call.Method {
		case "session":
			r.Session, r.Error = g.Session(ctx)
		case "gui.windows":
			r.Windows, r.Error = g.Windows(ctx, call.Session)
		case "gui.snapshot":
			r.Controls, r.Error = g.Controls(ctx, call.Window)
		case "gui.capture":
			im, code := g.Capture(ctx, call.Window)
			r.Error = code
			if code == "" {
				data = im.(*image.RGBA).Pix
				r.Hash = sha256.Sum256(data)
				r.Bytes = len(data)
			}
		case "gui.act":
			r.Error = guiCode(g.Act(ctx, call.Window, call.Action, call.Block, func() error {
				var allowed bool
				if !link.send(seq, nativeReply{Challenge: true}) || !link.get(seq, &allowed) || !allowed {
					return noHelper
				}
				return nil
			}))
		default:
			return os.ErrPermission
		}
		if !link.send(seq, r) {
			return io.ErrClosedPipe
		}
		if data != nil {
			for chunk := range slices.Chunk(data, 65536) {
				if !link.frame(seq, 2, chunk) {
					return io.ErrClosedPipe
				}
			}
			if !link.frame(seq, 3, nil) {
				return io.ErrClosedPipe
			}
		}
	}
	return nil
}
