//go:build arm64 && !ios

package main

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"octact/core/app"
	"octact/core/ports"
)

func TestPrivateState(t *testing.T) {
	h := platform{}
	dir := filepath.Join(t.TempDir(), "私有 #🐙")
	if err := h.Secure(dir); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(dir, "node.lock")
	f, err := h.Lock(lock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.Lock(lock); !h.InstanceBusy(err) {
		t.Fatal("expected exclusive lock", err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	for _, value := range []string{"旧", "新 🐙"} {
		if err = ports.SaveState(h, path, []byte(value)); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != value || h.CheckFile(path) != nil {
			t.Fatal("atomic replacement", err)
		}
	}
	if err = os.Chmod(path, 0644); err != nil || h.CheckFile(path) == nil {
		t.Fatal("accepted readable file", err)
	}
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Link(path, path+".hard"); err != nil || h.CheckFile(path) == nil {
		t.Fatal("accepted multiple links", err)
	}
	if err = os.Remove(path + ".hard"); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(path, path+".link"); err != nil || h.CheckFile(path+".link") == nil {
		t.Fatal("followed symlink", err)
	}
	if err = os.Symlink(dir, dir+".link"); err != nil || h.Secure(dir+".link") == nil {
		t.Fatal("followed instance symlink", err)
	}
	if err = os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(path, lock); err != nil {
		t.Fatal(err)
	}
	if _, err = h.Lock(lock); err == nil || h.InstanceBusy(err) {
		t.Fatal("followed lock symlink or masked failure", err)
	}
	if err = os.Chmod(dir, 0755); err != nil || h.Secure(dir) == nil || h.CheckFile(path) == nil {
		t.Fatal("accepted nonprivate directory", err)
	}
}

func TestPartialIdentityAndOverview(t *testing.T) {
	h := platform{}
	dir := filepath.Join(t.TempDir(), "旧身份")
	if err := h.Secure(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "key.pem"), []byte("incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Lock(filepath.Join(dir, "node.lock")); err == nil || h.InstanceBusy(err) {
		t.Fatal("would overwrite partial identity", err)
	}
	mem, avail, disk, free, err := h.Overview(dir)
	if err != nil || mem == 0 || disk == 0 || avail > mem || free > disk {
		t.Fatal("system overview", err)
	}
	if _, _, _, _, err := h.Overview(filepath.Join(dir, "不存在")); err == nil {
		t.Fatal("missing directory reported as healthy")
	}
}

func TestLANScope(t *testing.T) {
	l := link{index: 1, prefix: netip.MustParsePrefix("192.168.5.17/25")}
	for addr, want := range map[string]bool{
		"192.168.5.2:7680": true, "192.168.5.17:7680": false,
		"192.168.5.1:0": false, "192.168.5.0:1": false, "192.168.5.127:1": false,
		"192.168.5.128:7680": false, "192.168.6.2:7680": false,
		"127.0.0.1:7680": false, "203.0.113.1:7680": false, "[::ffff:192.168.5.2]:7680": false,
	} {
		if l.allows(netip.MustParseAddrPort(addr)) != want {
			t.Errorf("scope %s", addr)
		}
	}
	h := platform{}
	for _, addr := range []string{"0.0.0.0:0", "[::]:0", "[::1]:0", "test.invalid:7680", "203.0.113.10:7680", "100.64.0.1:7680", "169.254.1.2:7680"} {
		if _, err := h.ListenLAN(t.Context(), addr); !errors.Is(err, errLAN) {
			t.Errorf("unexpected listener %s: %v", addr, err)
		}
	}
	for _, addr := range []string{"192.168.1.2:7680", "test.invalid:7680", "203.0.113.10:7680", "127.0.0.2:7680", "[::1]:7680"} {
		if _, err := h.DialLAN(t.Context(), "127.0.0.1:1234", addr); !errors.Is(err, errLAN) {
			t.Errorf("unexpected dial %s: %v", addr, err)
		}
	}
}

func TestLoopbackLAN(t *testing.T) {
	// Exercise the same interface binding as LAN without exposing a port.
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	h := platform{listen: "127.0.0.1:0"}
	ln, err := h.ListenLAN(ctx, "0.0.0.0:7680")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	addr := ln.Addr().String()
	if !strings.HasPrefix(addr, "127.0.0.1:") {
		t.Fatal("listener not isolated")
	}
	out, err := h.DialLAN(ctx, addr, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	in, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if in.RemoteAddr().String() != out.LocalAddr().String() {
		t.Fatal("unexpected peer")
	}
}

func TestStatusCLI(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "新实例")
	t.Setenv("OCTACT_HOME", dir)
	h := platform{}
	var out, diag bytes.Buffer
	if rc := app.Run(h, []string{"version"}, &out, &diag); rc != 0 || !strings.Contains(out.String(), "darwin/arm64") || !strings.Contains(out.String(), "host_status") || strings.Contains(out.String(), "exec") {
		t.Fatal("runtime catalog")
	}
	for _, args := range [][]string{{"mcp"}, {"setup", "--list"}, {"update", "check"}, {"desktop"}, {"exec", "echo"}, {"v2", "fs_write"}, {"v2", "settings_update"}, {"tunnel_open"}} {
		out.Reset()
		diag.Reset()
		if rc := app.Run(h, args, &out, &diag); rc != 50 || out.Len() != 0 || diag.String() != "ERR_UNAVAILABLE\n" {
			t.Errorf("unavailable command %s: %d", args[0], rc)
		}
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal("offline commands created state")
	}
	if _, err := h.Exec(t.Context(), ports.ExecRequest{}); err != errUnavailable {
		t.Fatal("exec")
	}
	if _, err := h.StartProcess(ports.ProcessRequest{}); err != errUnavailable {
		t.Fatal("process")
	}
	if _, err := h.ListOSProcesses(""); err != errUnavailable {
		t.Fatal("process list")
	}
	if err := h.KillOSProcess(1<<31-1, false); err != errUnavailable {
		t.Fatal("process kill")
	}
	if _, err := h.OpenPTY(ports.PTYRequest{}); err != errUnavailable {
		t.Fatal("pty")
	}
}
