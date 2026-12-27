package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"octact/core/app"
	"octact/core/ports"
)

// This fixture is a separate native process. No window, WebView or input
// engine is required to exercise the authenticated display protocol.
type launch struct {
	ID, Private string
	Parent      int
}

func TestIndicatorProgressIsBounded(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var s webSurface
	done := make(chan struct{})
	go func() { s.readBarProgress(r); close(done) }()
	if _, err = w.Write([]byte{byte(indicatorStop), byte(indicatorSubscribe), byte(indicatorReceipt), 255}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		if s.barProgress.Load() != "bar-await-notice" || s.barFailure.Load() != nil {
			t.Fatal("progress overwrote failure state or accepted trailing data")
		}
	case <-time.After(time.Second):
		t.Fatal("progress reader held open after subscription")
	}
}

func TestIndicatorProcess(t *testing.T) {
	if os.Args[len(os.Args)-1] != "indicator-child" {
		return
	}
	var args launch
	if err := json.NewDecoder(os.Stdin).Decode(&args); err != nil {
		t.Fatal(err)
	}
	conn, err := testIPC(args.Parent).Dial(t.Context(), args.ID, "api")
	if err != nil {
		t.Fatal(err)
	}
	cfg := app.LocalConfig{Link: "A", Instance: args.ID, Role: "desktop", Peer: "daemon", Endpoint: "api", PrivateNonce: args.Private, Authorize: func(p ports.PeerIdentity, _ app.LocalRole) bool { return p.PID == args.Parent }}
	link, err := app.ConnectLocal(t.Context(), conn, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	sub, err := link.Call(map[string]any{"op": "watch", "id": "bar"})
	if err != nil {
		t.Fatal(err)
	}
	idle, err := sub.Receive(t.Context())
	if err != nil || idle.Message["state"] != "idle" {
		t.Fatal("idle")
	}
	fmt.Println("watching")
	notice, err := sub.Receive(t.Context())
	if err != nil || notice.Message["state"] != "controlled" || !strings.HasPrefix(fmt.Sprint(notice.Message["source"]), "peer_") || notice.Message["source"] == "peer_2" || notice.Message["method"] != "node.status" {
		t.Fatal("notice")
	}
	if err := sub.Send(map[string]any{"op": "visible", "generation": notice.Message["generation"]}); err != nil {
		t.Fatal(err)
	}
	<-link.Done()
}

func TestIndependentIndicatorExit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	id := instance()
	l := listen(t, id, "api")
	stop := listen(t, id, "stop")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestIndicatorProcess$", "--", "indicator-child")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	self, err := testIPC(os.Getpid()).CurrentIdentity()
	if err != nil {
		t.Fatal(err)
	}
	var raw [32]byte
	rand.Read(raw[:])
	cred := ports.IndicatorCreds{Instance: id, PID: cmd.Process.Pid, ExpectedBinary: exe, SessionID: self.SessionID, Generation: 9, LaunchNonce: base64.RawURLEncoding.EncodeToString(raw[:])}
	stopped := make(chan struct{})
	probe := func(ctx context.Context) error {
		cfg := app.LocalConfig{Link: "A", Instance: id, Role: "daemon", Peer: "cli", Endpoint: "stop", Authorize: authorize, Pause: func() {}}
		out := accept(ctx, stop, cfg)
		cfg.Role, cfg.Peer = "cli", "daemon"
		if err := app.ProbeStop(ctx, testIPC(os.Getpid()), cfg); err != nil {
			return err
		}
		b := <-out
		if b.err != nil {
			return b.err
		}
		b.link.Close()
		return nil
	}
	gate, err := app.RegisterIndicator(app.Registration{Credentials: cred, Verifier: nativeIndicator{sha256.Sum256(data), cred.Generation}, Probe: probe, Emergency: func() { close(stopped) }, SessionDone: ctx.Done()})
	if err != nil {
		t.Fatal(err)
	}
	out := accept(ctx, l, app.LocalConfig{Link: "A", Instance: id, Endpoint: "api", Role: "daemon", Peer: "desktop", Indicator: gate, Authorize: func(p ports.PeerIdentity, _ app.LocalRole) bool { return p.PID == cmd.Process.Pid }})
	if err := json.NewEncoder(stdin).Encode(launch{id, cred.LaunchNonce, os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	stdin.Close()
	b := <-out
	if b.err != nil {
		t.Fatal("child authentication", b.err)
	}
	defer b.link.Close()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "watching" || gate.Allowed() {
		t.Fatal("not watching")
	}
	if err := gate.Enter(ctx, "peer_2", "node.status"); err != nil || !gate.Allowed() {
		t.Fatal("visibility", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
		if gate.Allowed() {
			t.Fatal("open after exit")
		}
	case <-time.After(time.Second):
		t.Fatal("missed process loss")
	}
}

func TestRejectPipePeers(t *testing.T) {
	id := instance()
	l := listen(t, id, "admin")
	if _, err := testIPC(os.Getpid()).Listen(id, "admin"); err == nil {
		t.Fatal("second first instance")
	}
	name, _ := syscall.UTF16PtrFromString(l.Address())
	h0 := <-l.(*listener).pool
	var b [2048]byte
	var n uint32
	ok, _, e := advapi.NewProc("GetKernelObjectSecurity").Call(uintptr(h0), 4, uintptr(unsafe.Pointer(&b[0])), 2048, uintptr(unsafe.Pointer(&n)))
	// Relative security descriptor, ACL header, first ACE mask.
	if ok == 0 {
		t.Fatal(e)
	}
	off := binary.LittleEndian.Uint32(b[16:20])
	if off == 0 || off > uint32(len(b)-16) || binary.LittleEndian.Uint16(b[off+4:]) != 1 || binary.LittleEndian.Uint32(b[off+12:]) != pipeAccess || pipeAccess&4 != 0 {
		t.Fatal("unexpected pipe DACL")
	}
	l.(*listener).pool <- h0
	// Exercise CreateNamedPipeW itself: CreateFileW opens only the client end.
	h, _, err := createPipe.Call(uintptr(unsafe.Pointer(name)), 3|syscall.FILE_FLAG_OVERLAPPED, rejectRemote, 8, 65536, 65536, 0, 0)
	if syscall.Handle(h) != syscall.InvalidHandle {
		syscall.CloseHandle(syscall.Handle(h))
		t.Fatal("second server")
	}
	if err != syscall.ERROR_ACCESS_DENIED && err != syscall.Errno(231) {
		t.Fatal(err)
	}
	if conn, err := testIPC(-1).Dial(t.Context(), id, "admin"); err == nil {
		conn.Close()
		t.Fatal("unverified server")
	}
	// Use an isolated endpoint so the dropped connection cannot satisfy Accept.
	for _, reason := range []string{"instance", "role", "authorization", "SID"} {
		t.Run(reason, func(t *testing.T) {
			id := instance()
			l := listen(t, id, "admin")
			s := app.LocalConfig{Link: "A", Instance: id, Role: "daemon", Peer: "cli", Endpoint: "admin", Authorize: authorize}
			c := s
			c.Role, c.Peer = "cli", "daemon"
			switch reason {
			case "instance":
				c.Instance = instance()
			case "role":
				c.Role = "desktop"
			case "SID":
				l.(*listener).sid = "S-1-0-0"
			case "authorization":
				s.Authorize = func(ports.PeerIdentity, app.LocalRole) bool { return false }
			}
			out := accept(t.Context(), l, s)
			conn, err := testIPC(os.Getpid()).Dial(t.Context(), id, "admin")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.ConnectLocal(t.Context(), conn, c); err == nil {
				t.Fatal("bad client accepted")
			}
			if b := <-out; b.err == nil {
				t.Fatal("server accepted")
			}
		})
	}
}
