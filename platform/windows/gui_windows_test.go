package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"octact/core/app"
	"octact/core/ports"
)

// No SwitchDesktop, foreground changes, global injection or enumeration of
// the interactive desktop. Desktop-bound calls execute on the fixture thread.
type isolatedGUI struct {
	h, button, edit uintptr
	jobs            chan func()
	clicks          int
}

func createFixture(d *isolatedGUI) error {
	name, _ := syscall.UTF16PtrFromString("Octact-" + instance())
	desk := win("CreateDesktopW", uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x1ff, 0)
	if desk == 0 {
		return fmt.Errorf("private desktop unavailable")
	}
	tid, _, _ := kernel.NewProc("GetCurrentThreadId").Call()
	old := win("GetThreadDesktop", tid)
	if old == 0 || win("SetThreadDesktop", desk) == 0 {
		win("CloseDesktop", desk)
		return fmt.Errorf("desktop isolation failed")
	}
	defer func() { win("SetThreadDesktop", old); win("CloseDesktop", desk) }()
	create := func(parent uintptr, class, label string, style, x, y, w, h uintptr) uintptr {
		c, _ := syscall.UTF16PtrFromString(class)
		s, _ := syscall.UTF16PtrFromString(label)
		return win("CreateWindowExW", 0, uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(s)), style, x, y, w, h, parent, 0, 0, 0)
	}
	d.h = create(0, "STATIC", "自动化验收 · 独立窗口", 0x10cf0000, 20, 20, 820, 430)
	if d.h == 0 {
		return fmt.Errorf("window creation")
	}
	defer win("DestroyWindow", d.h)
	create(d.h, "STATIC", "Octact    /    窗口与控件测试", 0x50000000, 30, 38, 500, 45)
	create(d.h, "STATIC", "", 0x50000007, 28, 90, 710, 4)
	d.button = create(d.h, "BUTTON", "确认动作", 0x50000003, 30, 135, 175, 42)
	d.edit = create(d.h, "EDIT", "输入示例", 0x50800080, 235, 135, 400, 42)
	create(d.h, "STATIC", "", 0x50000004, 30, 230, 200, 84)
	create(d.h, "STATIC", "", 0x50000005, 232, 230, 200, 84)
	create(d.h, "STATIC", "", 0x50000006, 434, 230, 200, 84)
	if d.button == 0 || d.edit == 0 {
		return fmt.Errorf("child creation")
	}
	win("UpdateWindow", d.h)
	for job := range d.jobs {
		job()
	}
	return nil
}
func fixture(t *testing.T) *isolatedGUI {
	d := &isolatedGUI{jobs: make(chan func())}
	end := make(chan error, 1)
	go func() { runtime.LockOSThread(); end <- createFixture(d) }()
	select {
	case e := <-end:
		t.Fatal(e)
	case d.jobs <- func() {}:
	}
	t.Cleanup(func() {
		close(d.jobs)
		if err := <-end; err != nil {
			t.Error(err)
		}
		t.Log("isolated HWND and desktop closed")
	})
	return d
}
func (d *isolatedGUI) run(f func()) {
	done := make(chan struct{})
	d.jobs <- func() { defer close(done); f() }
	<-done
}
func (d *isolatedGUI) Session(context.Context) (ports.SessionInfo, ports.GUIError) {
	r := ports.Rect{Width: 1280, Height: 720}
	return ports.SessionInfo{Generation: "fixture", Primary: "Ctrl", Displays: []ports.Display{{ID: "fixture", Scale: 1, Physical: r, Logical: r}}}, ""
}
func (d *isolatedGUI) Windows(_ context.Context, session string) (out []ports.Window, e ports.GUIError) {
	d.run(func() {
		key, list := registerList()
		defer callbacks.Delete(key)
		if win("EnumWindows", windowCallback, key) == 0 {
			e = noSession
			return
		}
		for _, h := range list.handles {
			if h == d.h && win("IsWindowVisible", h) != 0 {
				var w ports.Window
				w, e = windowOf(h, session)
				out = append(out, w)
			}
		}
	})
	return
}
func (d *isolatedGUI) Controls(ctx context.Context, w ports.Window) (nodes []ports.Element, e ports.GUIError) {
	d.run(func() { nodes, e = controls(ctx, w) })
	return
}
func (d *isolatedGUI) OCR(context.Context, ports.Window, *ports.Bounds) ([]ports.Word, ports.GUIError) {
	return nil, "ERR_UNAVAILABLE"
}
func (d *isolatedGUI) Capture(_ context.Context, w ports.Window) (im image.Image, e ports.GUIError) {
	d.run(func() { im, e = printWindow(w) })
	return
}
func (d *isolatedGUI) Act(ctx context.Context, w ports.Window, a ports.Action, _ int, gate func() error) (err error) {
	if handleID(w.ID) != d.h || a.Target == nil || !(a.Action == "click" && handleID(a.Target.ID) == d.button || a.Action == "set_value" && handleID(a.Target.ID) == d.edit) {
		return staleGUI
	}
	d.run(func() {
		err = nativeAction(ctx, w, a, gate)
		if err == nil && a.Action == "click" {
			d.clicks++
		}
	})
	return
}
func TestGUIIsolated(t *testing.T) {
	d := fixture(t)
	root := fixtureRoot(t)
	b := &bench{dir: filepath.Join(root, "bravo"), desktop: d}
	stopB := b.start(t)
	out := filepath.Join(root, "out")
	if err := os.Mkdir(out, 0700); err != nil {
		t.Fatal(err)
	}
	b.policy(t, "local_scopes", "[readonly, gui.inspect, gui.input]", "allow_input", "true", "allowed_write_roots", encode([]string{out}), "allowed_read_roots", encode([]string{out}))
	call := func(method string, payload obj, want string, extra ...string) obj {
		args := append([]string{"gui", method, "--params", encode(payload)}, extra...)
		return b.want(t, want, args...)
	}
	window := func() string {
		list := call("windows", obj{}, "OK")["items"].([]any)
		if len(list) != 1 || list[0].(obj)["title"] != "自动化验收 · 独立窗口" {
			t.Fatal("expected the isolated window")
		}
		return list[0].(obj)["window"].(string)
	}
	w := window()
	target := obj{"window": w}
	snapshot := func() map[string]string {
		refs := map[string]string{}
		for _, v := range call("snapshot", target, "OK")["items"].([]any) {
			item := v.(obj)
			refs[item["name"].(string)] = item["ref"].(string)
		}
		return refs
	}
	refs := snapshot()
	t.Log("isolated window and snapshot obtained")
	if refs["确认动作"] == "" || refs["输入示例"] == "" {
		t.Fatal("missing isolated control references")
	}
	call("ocr", target, "ERR_UNAVAILABLE")
	file := filepath.Join(out, "sample-capture.jpg")
	result := call("capture", target, "OK", "--output", file)
	if rc, _ := b.run(t.Context(), "gui", "capture", "--output", file, "--params", encode(target)); rc == 0 {
		t.Fatal("overwrote existing output")
	}
	data, err := os.ReadFile(file)
	im, e := jpeg.Decode(bytes.NewReader(data))
	if err != nil || e != nil || len(data) > 204800 || max(im.Bounds().Dx(), im.Bounds().Dy()) > 1280 || fmt.Sprintf("%x", sha256.Sum256(data)) != result["sha256"] {
		t.Fatal("JPEG integrity", e, err)
	}
	t.Logf("PrintWindow JPEG %dx%d q=78 bytes=%d sha256=%x", im.Bounds().Dx(), im.Bounds().Dy(), len(data), sha256.Sum256(data))
	if path := os.Getenv("OCTACT_GUI_SAMPLE"); path != "" {
		f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			t.Fatal(e)
		}
		_, e = f.Write(data)
		if f.Close() != nil || e != nil {
			t.Fatal(e)
		}
	}
	for _, mode := range []string{"appeared", "gone", "text", "enabled"} {
		for _, success := range []bool{true, false} {
			q := "独立窗口"
			want := "OK"
			if !success {
				want = "ERR_TIMEOUT"
			}
			p := obj{"condition": mode}
			if mode == "text" || mode == "enabled" {
				// Each independent wait needs a current 30-second window lease.
				p["window"] = window()
				q = "确认动作"
			}
			if success == (mode == "gone") {
				q = "不存在"
			}
			p["query"] = q
			t.Log("gui.wait", mode, want)
			if success {
				call("wait", p, want)
			} else {
				call("wait", p, want, "--timeout-ms", "450")
			}
		}
	}
	// Keep the same lease and request ID for both attempts. Refresh only
	// before starting the action group, never in response to a failed act.
	w = window()
	target = obj{"window": w}
	refs = snapshot()
	click := obj{"action": "click", "window": w, "ref": refs["确认动作"]}
	id := "0194b1e8-8f2a-7d3c-9c12-4a2b3c4d5e6f"
	for range 2 {
		r := call("act", click, "OK", "--request-id", id)
		if len(r) != 1 || r["ok"] != true {
			t.Fatal(r)
		}
	}
	d.run(func() {
		if d.clicks != 1 || win("SendMessageW", d.button, 0xf0, 0, 0) != 1 {
			t.Error("button not toggled exactly once")
		}
	})
	refreshed := snapshot()
	call("act", click, "ERR_ELEMENT_STALE")
	call("act", obj{"action": "set_value", "window": w, "ref": refreshed["输入示例"], "text": "验收完成"}, "OK")
	if snapshot()["验收完成"] == "" {
		t.Fatal("text not accepted")
	}
	t.Log("isolated BM_CLICK and WM_SETTEXT verified; duplicate applied once, no image; active-session foreground gate substituted for detached fixture")
	if bin := os.Getenv("OCTACT_GUI_BIN"); bin != "" {
		guiLoopback(t, b, root, bin)
	}
	d.run(func() { win("ShowWindow", d.h, 0) })
	call("wait", obj{"condition": "gone", "query": "独立窗口"}, "OK")
	stopB()
}

func guiLoopback(t *testing.T, b *bench, root, bin string) {
	a := &bench{dir: filepath.Join(root, "alpha")}
	stop := a.start(t)
	addr := "127.0.0.1:" + strconv.Itoa(freePort(t))
	b.ok(t, "serve", "--listen", addr)
	fp := a.pair(t, b)
	b.policy(t, "inbound_max_scopes", "[readonly, gui.inspect]")
	gen := int(b.ok(t, "peers", "--direction", "inbound")["items"].([]any)[0].(obj)["generation"].(float64))
	b.ok(t, "grant", "--fp", fp, "--generation", strconv.Itoa(gen), "--scopes", "readonly,gui.inspect")
	a.policy(t, "local_scopes", "[readonly, gui.inspect]", "outbound_targets", "[bench-b]")
	stop()
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	daemon := exec.CommandContext(ctx, bin, "daemon", "--instance-dir", a.dir)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { daemon.Process.Kill(); daemon.Wait(); t.Log("MCP daemon stopped", daemon.Process.Pid) }()
	time.Sleep(time.Second)
	if daemon.ProcessState != nil {
		t.Fatal("daemon unavailable")
	}
	cmd := exec.CommandContext(ctx, bin, "mcp", "--instance-dir", a.dir)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
		t.Log("MCP stopped", cmd.Process.Pid)
	}()
	send := json.NewEncoder(in)
	read := json.NewDecoder(out)
	seq := 0
	request := func(method string, p obj) obj {
		seq++
		if e := send.Encode(obj{"jsonrpc": "2.0", "id": seq, "method": method, "params": p}); e != nil {
			t.Fatal(e)
		}
		var r obj
		if e := read.Decode(&r); e != nil || r["error"] != nil || r["id"] != float64(seq) {
			t.Fatal("MCP protocol", e, r)
		}
		return r["result"].(obj)
	}
	request("initialize", obj{"protocolVersion": "2025-11-25", "clientInfo": obj{"name": "gui-test", "version": "1"}, "capabilities": obj{}})
	send.Encode(obj{"jsonrpc": "2.0", "method": "notifications/initialized", "params": obj{}})
	names := map[string]bool{}
	for _, item := range request("tools/list", obj{})["tools"].([]any) {
		names[item.(obj)["name"].(string)] = true
	}
	for _, name := range []string{"ui_windows", "ui_snapshot", "ui_capture", "ui_ocr", "ui_act"} {
		if !names[name] {
			t.Fatal(name)
		}
	}
	t.Log("tools/list", names)
	state := request("tools/call", obj{"name": "host_status", "arguments": obj{"host": "local", "payload": obj{}}})
	if state["isError"] != false {
		t.Fatal("production status", state)
	}
	actual := state["structuredContent"].(obj)["result"].(obj)
	t.Log("production helper status", actual["display_server"], actual["gui_ready"], actual["gui_unavailable_reason"], "display count", len(actual["displays"].([]any)))
	tool := func(name string, p obj) obj {
		r := request("tools/call", obj{"name": name, "arguments": obj{"host": "bench-b", "payload": p}})
		if r["isError"] != false {
			t.Fatal(name, r["structuredContent"])
		}
		t.Log("tools/call", name, "OK")
		return r
	}
	w := tool("ui_windows", obj{})["structuredContent"].(obj)["result"].(obj)["items"].([]any)[0].(obj)["window"]
	tool("ui_snapshot", obj{"window": w})
	r := tool("ui_capture", obj{"window": w})
	block := r["content"].([]any)[1].(obj)
	data, e := base64.StdEncoding.DecodeString(block["data"].(string))
	if e != nil || block["type"] != "image" || block["mimeType"] != "image/jpeg" || fmt.Sprintf("%x", sha256.Sum256(data)) != r["structuredContent"].(obj)["result"].(obj)["sha256"] {
		t.Fatal("invalid MCP image")
	}
	t.Log("Yamux + IPC + MCP image/jpeg base64", len(data), "bytes")
	b.ok(t, "serve", "--off")
	if c, e := net.DialTimeout("tcp", addr, 100*time.Millisecond); e == nil {
		c.Close()
		t.Fatal("listener leaked")
	}
	t.Log("loopback listener closed", addr)
}

// Measure the real preallocated write-through slot. The durable callback
// publishes both timestamps to the test only after the write has completed.
type timedReceipt struct {
	io.WriteCloser
	bench *bench
}

func (r timedReceipt) Write(p []byte) (int, error) {
	r.bench.receiptStart = time.Now()
	n, err := r.WriteCloser.Write(p)
	r.bench.receiptEnd = time.Now()
	return n, err
}

func (h *bench) OpenReceipt(path string) (io.WriteCloser, error) {
	r, err := h.platform.OpenReceipt(path)
	if err != nil || h.recorded == nil {
		return r, err
	}
	return timedReceipt{r, h}, nil
}

func (h *bench) PauseDurable(a, b time.Time) {
	if h.recorded != nil {
		h.recorded <- [2]time.Time{a, b}
	}
}
func TestGUIStop(t *testing.T) {
	fixture := fixture(t)
	for _, msg := range []nativeMessage{
		{kind: 0x201},
		{kind: trayEvent, wp: 1, lp: 0x201},              // queued before NIM_SETVERSION
		{kind: trayEvent, wp: 0x1234, lp: 1<<16 | 0x201}, // version 4
	} {
		busy := msg.kind == trayEvent
		h := &bench{recorded: make(chan [2]time.Time, 1), dir: filepath.Join(fixtureRoot(t), "stoptest")}
		shutdown := h.start(t)
		local := h.IPC(h.dir)
		userID, e := local.CurrentIdentity()
		if e != nil {
			t.Fatal(e)
		}
		hash := sha256.Sum256([]byte(userID.AccountID + "\x00" + h.dir))
		id := fmt.Sprintf("%x", hash[:16])
		c, e := local.Dial(t.Context(), id, ports.EndpointStop)
		if e != nil {
			t.Fatal(e)
		}
		link, e := app.ConnectLocal(t.Context(), c, app.LocalConfig{Link: "A", Instance: id, Endpoint: ports.EndpointStop, Role: "desktop", Peer: "daemon", Authorize: authorize})
		if e != nil {
			t.Fatal(e)
		}
		api, e := local.Dial(t.Context(), id, ports.EndpointAPI)
		if e != nil {
			t.Fatal(e)
		}
		check, e := app.ConnectLocal(t.Context(), api, app.LocalConfig{Link: "A", Instance: id, Endpoint: ports.EndpointAPI, Role: "cli", Peer: "daemon", Authorize: authorize})
		if e != nil {
			t.Fatal(e)
		}
		var wg sync.WaitGroup
		ctx, cancel := context.WithCancel(t.Context())
		if busy {
			for range 3 {
				wg.Go(func() {
					for ctx.Err() == nil {
						h.run(ctx, "status")
					}
				})
			}
			time.Sleep(50 * time.Millisecond)
		}
		var start time.Time
		var err error
		fixture.run(func() {
			bar, e := createBar()
			if e != nil {
				err = e
				return
			}
			defer win("DestroyWindow", bar)
			start = time.Now()
			if win("PostMessageW", bar, uintptr(msg.kind), msg.wp, msg.lp) == 0 {
				err = os.ErrInvalid
				return
			}
			var incoming nativeMessage
			if win("PeekMessageW", uintptr(unsafe.Pointer(&incoming)), bar, uintptr(msg.kind), uintptr(msg.kind), 1) == 0 || !stopEvent(incoming) {
				err = os.ErrInvalid
				return
			}
			err = stopNow(t.Context(), link)
		})
		ack := time.Since(start)
		cancel()
		ch, probeErr := check.Call(obj{"op": "call", "target": "local", "rpc": obj{"jsonrpc": "2.0", "id": "probe", "method": "node.status", "params": obj{"timeout_ms": 1000, "payload": obj{}}}})
		if probeErr != nil {
			t.Fatal(probeErr)
		}
		event, probeErr := ch.Receive(t.Context())
		blocked := time.Since(start)
		check.Close()
		wg.Wait()
		link.Close()
		if err != nil || probeErr != nil || !strings.Contains(encode(event.Message), "ERR_REMOTE_PAUSED") {
			t.Fatal("expected rejection", err, probeErr, event.Message)
		}
		var at [2]time.Time
		select {
		case at = <-h.recorded:
		case <-time.After(2 * time.Second):
			t.Fatal("missing receipt")
		}
		data, e := os.ReadFile(filepath.Join(h.dir, "pause.audit"))
		if e != nil || !strings.Contains(string(data), "admin.pause") {
			t.Fatal("missing audit receipt")
		}
		total := at[1].Sub(start)
		t.Logf("receipt scheduling+encode=%s slot seek+write-through=%s completion=%s", h.receiptStart.Sub(at[0]), h.receiptEnd.Sub(h.receiptStart), at[1].Sub(h.receiptEnd))
		t.Logf("isolated click message busy=%v latch+queue fence=%s stop ack=%s rejection observed=%s pause.audit durable=%s", busy, at[0].Sub(start), ack, blocked, total)
		if total >= 100*time.Millisecond || ack >= 100*time.Millisecond || blocked >= 100*time.Millisecond {
			t.Error("stop deadline")
		}
		shutdown()
	}
}
