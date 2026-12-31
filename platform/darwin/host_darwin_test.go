//go:build arm64 && !ios

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"octact/core/app"
	"octact/core/ports"
)

func TestTransferDirectory(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	instance := filepath.Join(home, "state")
	root := filepath.Join(home, "data")
	for _, dir := range []string{instance, filepath.Join(instance, "audit"), root} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(home, "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	h := platform{}
	for _, dir := range []string{home, instance, filepath.Join(instance, "audit"), alias, root + "/../data"} {
		if d, err := h.OpenTransferDirectory(dir, instance); err == nil {
			d.Close()
			t.Fatal("accepted invalid directory")
		}
	}
	d, err := h.OpenTransferDirectory(root, instance)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	outside := filepath.Join(home, "outside")
	if os.WriteFile(outside, []byte("keep"), 0600) != nil || os.Symlink(outside, filepath.Join(root, "sym")) != nil || os.Link(outside, filepath.Join(root, "hard")) != nil {
		t.Fatal("fixture")
	}
	write := func(w io.Writer) error { _, err := io.WriteString(w, "new"); return err }
	for _, name := range []string{".", "..", "../outside", "sym", "hard", "/abs", "nested/name"} {
		if f, err := d.OpenSource(name); err == nil {
			f.Close()
			t.Fatal("unexpected source", name)
		}
		if d.Receive(t.Context(), name, write) == nil {
			t.Fatal("overwrote", name)
		}
	}
	if data, _ := os.ReadFile(outside); string(data) != "keep" {
		t.Fatal("outside file changed")
	}
	// The directory descriptor stays pinned even if the pathname changes.
	moved := root + "-old"
	if os.Rename(root, moved) != nil || os.Symlink(home, root) != nil {
		t.Fatal("move")
	}
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- d.Receive(t.Context(), "新", write) }()
	}
	if (<-done == nil) == (<-done == nil) {
		t.Fatal("expected one exclusive publish")
	}
	if _, err := os.Stat(filepath.Join(home, "新")); !os.IsNotExist(err) {
		t.Fatal("followed replacement")
	}
	if err := h.CheckFile(filepath.Join(moved, "新")); err != nil {
		t.Fatal(err)
	}
	if parts, _ := filepath.Glob(filepath.Join(moved, ".octact-*")); len(parts) != 0 {
		t.Fatal("staging leak")
	}
}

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
		if _, err := h.LANSource(addr); !errors.Is(err, errLAN) {
			t.Errorf("unexpected source %s: %v", addr, err)
		}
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
	if src, err := h.LANSource("127.0.0.1:7680"); err != nil || src != "127.0.0.1:0" {
		t.Fatal("outbound loopback", err)
	}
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
	for _, args := range [][]string{{"v2", "mcp"}, {"setup", "--agent", "all"}, {"update", "check"}, {"desktop"}, {"exec", "echo"}, {"v2", "fs_write"}, {"v2", "settings_update"}, {"tunnel_open"}} {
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

func TestStatusSetupStdio(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	instance := filepath.Join(home, "目标 🐙")
	file := filepath.Join(home, "合成.json")
	t.Setenv("HOME", home)
	t.Setenv("OCTACT_SETUP_HOME", home)
	t.Setenv("OCTACT_HOME", instance)
	t.Setenv("OCTACT_ORCA_MCP_CONFIG", file)
	var stdout, diag bytes.Buffer
	run := func(input string, args ...string) {
		t.Helper()
		stdout.Reset()
		diag.Reset()
		if rc := app.Execute(t.Context(), platform{}, args, io.NopCloser(strings.NewReader(input)), &stdout, &diag); rc != 0 || diag.Len() != 0 {
			t.Fatal(args[0], rc)
		}
	}
	run("", "setup", "--agent", "orca")
	var config struct {
		MCPServers map[string]struct{ Args []string }
	}
	data, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(data, &config) != nil {
		t.Fatal("setup config", err)
	}
	args := config.MCPServers["octact"].Args
	if len(args) != 3 || args[0] != "mcp" || args[1] != "--instance-dir" || args[2] != instance {
		t.Fatal("wrong instance")
	}
	t.Setenv("OCTACT_HOME", filepath.Join(home, "other"))
	const input = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"host_status"}}
`
	t.Setenv("SHELL", "/中文/🐙")
	run(input, args...)
	if !strings.Contains(stdout.String(), "/中文/🐙") {
		t.Fatal("missing UTF-8 status")
	}
	if _, err = os.Stat(filepath.Join(instance, "config.json")); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(os.Getenv("OCTACT_HOME")); !os.IsNotExist(err) {
		t.Fatal("used environment over explicit instance")
	}
	t.Setenv("SHELL", "\xff")
	run(input, args...)
	if !strings.Contains(stdout.String(), "ERR_ENCODING") || strings.ContainsRune(stdout.String(), '\ufffd') {
		t.Fatal("malformed shell was not rejected")
	}
}
