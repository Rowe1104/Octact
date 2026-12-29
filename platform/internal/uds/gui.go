//go:build linux

package uds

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
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"octact/core/ports"
)

// Native Helper protocol over a private socketpair. Distribution sets a
// fixed image digest at link time. No lookup via PATH or user preferences.
type helper struct {
	life     context.Context
	pins     GUIHashes
	backend  string
	mu       sync.Mutex
	conn     *os.File
	process  *os.Process
	seq      uint32
	failures int
	retry    time.Time
}

const unavailable ports.GUIError = "ERR_UNAVAILABLE"

const helperPath = "/usr/libexec/octact/gui-helper"

// GUIHashes are build-time pins for the three desktop-only components.
type GUIHashes struct{ Helper, Portal, X11 string }

func GUI(ctx context.Context, pins GUIHashes, backend string) ports.Desktop {
	if len(pins.Helper) != 64 || len(pins.Portal) != 64 || len(pins.X11) != 64 || os.Geteuid() == 0 || backend != "x11" && backend != "wayland" {
		return nil
	}
	h := &helper{life: ctx, pins: pins, backend: backend}
	context.AfterFunc(ctx, func() { h.mu.Lock(); defer h.mu.Unlock(); h.stop() })
	return h
}
func (h *helper) stop() {
	if h.conn != nil {
		h.conn.Close()
		h.conn = nil
	}
	if h.process != nil {
		_ = h.process.Kill()
		_, _ = h.process.Wait()
		h.process = nil
	}
}
func (h *helper) bad() ports.GUIError {
	h.stop()
	h.retry = time.Now().Add(time.Second << min(2, h.failures))
	h.failures++
	return unavailable
}
func owner(info os.FileInfo) uint32 {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ^uint32(0)
	}
	return st.Uid
}

func trusted(path string) bool {
	for {
		info, e := os.Lstat(path)
		if e != nil || owner(info) != 0 || info.Mode()&(os.ModeSymlink|0022) != 0 {
			return false
		}
		if filepath.Dir(path) == path {
			return true
		}
		path = filepath.Dir(path)
	}
}
func verifiedFile(path, pin string, mode os.FileMode) bool {
	if !trusted(path) {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode() != mode {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	hash := sha256.New()
	_, err = io.Copy(hash, f)
	f.Close()
	return err == nil && fmt.Sprintf("%x", hash.Sum(nil)) == pin
}

func validGUIHello(hello map[string]any, nonce, instance string, generation int) bool {
	return len(hello) == 6 &&
		hello["role"] == "gui" &&
		hello["v"] == float64(1) &&
		hello["nonce"] == nonce &&
		hello["instance"] == instance &&
		hello["op"] == "hello" &&
		hello["generation"] == float64(generation)
}

func (h *helper) start() bool {
	if h.life.Err() != nil || !verifiedFile(helperPath, h.pins.Helper, 0755) ||
		!verifiedFile("/usr/libexec/octact/portal.py", h.pins.Portal, 0644) ||
		!verifiedFile("/usr/libexec/octact/x11.so", h.pins.X11, 0644) {
		return false
	}
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		return false
	}
	syscall.CloseOnExec(pair[0])
	syscall.CloseOnExec(pair[1])
	child := os.NewFile(uintptr(pair[1]), "helper")
	defer child.Close()
	if syscall.SetNonblock(pair[0], true) != nil {
		syscall.Close(pair[0])
		return false
	}
	h.conn = os.NewFile(uintptr(pair[0]), "desktop")
	bootstrap, send, err := os.Pipe()
	if err != nil {
		return false
	}
	defer bootstrap.Close()
	defer send.Close()
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer null.Close()
	env := []string{"PATH=/usr/bin:/bin"}
	for _, key := range []string{"HOME", "USER", "LANG", "XDG_SESSION_ID", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "WAYLAND_DISPLAY", "DISPLAY", "XAUTHORITY", "XDG_SESSION_TYPE"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	h.process, err = os.StartProcess(helperPath, []string{helperPath}, &os.ProcAttr{Files: []*os.File{null, null, null, child, bootstrap}, Dir: "/", Env: env})
	if err != nil {
		return false
	}
	var random [48]byte
	rand.Read(random[:])
	nonce := base64.RawURLEncoding.EncodeToString(random[:32])
	instance := fmt.Sprintf("%x", random[32:])
	boot := map[string]any{"nonce": nonce, "instance": instance, "parent": os.Getpid(), "generation": h.failures + 1, "backend": h.backend}
	if json.NewEncoder(send).Encode(boot) != nil || send.Close() != nil {
		return false
	}
	if h.conn.SetDeadline(time.Now().Add(3*time.Second)) != nil {
		return false
	}
	var hello map[string]any
	if !h.receive(1, 0, &hello) || !validGUIHello(hello, nonce, instance, h.failures+1) {
		return false
	}
	hello["role"] = "daemon"
	h.seq = 0
	return h.send(0, hello)
}
func (h *helper) send(n uint32, v any) bool {
	b, e := json.Marshal(v)
	if e != nil || len(b) > 1<<20 {
		return false
	}
	header := binary.BigEndian.AppendUint32(nil, uint32(len(b)))
	header = binary.BigEndian.AppendUint32(append(header, 1), n)
	_, e = h.conn.Write(append(header, b...))
	return e == nil
}
func (h *helper) frame(k byte, ch uint32, limit int) ([]byte, bool) {
	var head [9]byte
	if _, e := io.ReadFull(h.conn, head[:]); e != nil || head[4] != k || binary.BigEndian.Uint32(head[5:]) != ch {
		return nil, false
	}
	n := int(binary.BigEndian.Uint32(head[:]))
	if n > limit || n == 0 && k != 3 {
		return nil, false
	}
	data := make([]byte, n)
	_, e := io.ReadFull(h.conn, data)
	return data, e == nil
}
func (h *helper) receive(k byte, ch uint32, v any) bool {
	b, ok := h.frame(k, ch, 1<<20)
	if !ok || !utf8.Valid(b) || bytes.Contains(b, []byte("\uFFFD")) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v) == nil && dec.Decode(new(any)) == io.EOF
}

type response struct {
	Result json.RawMessage `json:"result"`
	Error  ports.GUIError  `json:"error"`
	Bytes  int             `json:"bytes"`
	SHA    string          `json:"sha256"`
}
type object = map[string]any

func (h *helper) call(ctx context.Context, method string, w ports.Window, args object, v any, check func() error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.life.Err() != nil || ctx.Err() != nil || h.failures > 3 || time.Now().Before(h.retry) {
		return unavailable
	}
	if h.conn == nil && !h.start() {
		return h.bad()
	}
	deadline := time.Now().Add(10 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if h.conn.SetDeadline(deadline) != nil {
		return h.bad()
	}
	conn := h.conn
	done := make(chan struct{})
	cancel := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()); close(done) })
	defer func() {
		if !cancel() {
			<-done
		}
	}()
	h.seq++
	if w.ID != "" {
		args["window"] = w.ID
		args["session"] = w.Session
		args["pid"] = w.PID
	}
	if check != nil {
		if e := check(); e != nil {
			return e
		}
	}
	if !h.send(h.seq, object{"op": "call", "generation": h.failures + 1, "method": method, "payload": args}) {
		return h.bad()
	}
	var r response
	if !h.receive(1, h.seq, &r) {
		return h.bad()
	}
	if r.Error != "" {
		if !strings.HasPrefix(string(r.Error), "ERR_") {
			return h.bad()
		}
		return r.Error
	}
	if imageOut, ok := v.(*image.Image); ok {
		if r.Bytes < 1 || r.Bytes > 4<<20 {
			return h.bad()
		}
		var data bytes.Buffer
		for data.Len() < r.Bytes {
			b, ok := h.frame(2, h.seq, min(65536, r.Bytes-data.Len()))
			if !ok {
				return h.bad()
			}
			data.Write(b)
		}
		if _, ok := h.frame(3, h.seq, 0); !ok || fmt.Sprintf("%x", sha256.Sum256(data.Bytes())) != r.SHA {
			return h.bad()
		}
		cfg, e := png.DecodeConfig(bytes.NewReader(data.Bytes()))
		if e != nil || cfg.Width*cfg.Height > 24<<20 {
			return h.bad()
		}
		im, e := png.Decode(&data)
		if e != nil {
			return h.bad()
		}
		*imageOut = im
	} else if len(r.Result) == 0 || string(r.Result) == "null" || json.Unmarshal(r.Result, v) != nil {
		return h.bad()
	}
	return nil
}
func status(err error) ports.GUIError {
	if err == nil {
		return ""
	}
	if e, ok := err.(ports.GUIError); ok {
		return e
	}
	return unavailable
}
func (h *helper) Session(ctx context.Context) (v ports.SessionInfo, e ports.GUIError) {
	e = status(h.call(ctx, "session", ports.Window{}, object{}, &v, nil))
	return
}
func (h *helper) Windows(ctx context.Context, session string) (v []ports.Window, e ports.GUIError) {
	e = status(h.call(ctx, "gui.windows", ports.Window{}, object{"session": session}, &v, nil))
	return
}
func (h *helper) Controls(ctx context.Context, w ports.Window) (v []ports.Element, e ports.GUIError) {
	e = status(h.call(ctx, "gui.snapshot", w, object{}, &v, nil))
	return
}
func (h *helper) Capture(ctx context.Context, w ports.Window) (v image.Image, e ports.GUIError) {
	e = status(h.call(ctx, "gui.capture", w, object{}, &v, nil))
	return
}
func (h *helper) Act(ctx context.Context, w ports.Window, a ports.Action) error {
	// A v1 helper does not implement modifier chords, drag paths or
	// secondary UIA actions. Do not let it interpret these as plain clicks.
	if len(a.Modifiers) > 0 {
		return unavailable
	}
	switch a.Action {
	case "click", "right_click", "focus", "set_value":
	default:
		return unavailable
	}
	var ok bool
	if err := h.call(ctx, "gui.act", w, object{"action": a, "block_ms": 0}, &ok, nil); err != nil {
		return err
	}
	if !ok {
		return ports.GUIError("ERR_INPUT_FAILED")
	}
	return nil
}
