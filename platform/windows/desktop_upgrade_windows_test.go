package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"octact/core/app"
	"octact/core/testdata/updatetest"
)

// The downloaded installer is a byte-for-byte copy of the test executable.
// Only the isolated child processes know the private test directory.
func TestMain(m *testing.M) {
	if dir := os.Getenv("OCTACT_TEST_UPGRADE"); dir != "" && len(os.Args) > 1 && os.Args[1] == "/SILENT" {
		if err := fakeSetup(dir); err != nil {
			os.WriteFile(filepath.Join(dir, "failed"), []byte(err.Error()), 0600)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeSetup(dir string) error {
	if !slices.Equal(os.Args[1:], []string{"/SILENT", "/SP-", "/SUPPRESSMSGBOXES", "/NORESTART", "/NOCLOSEAPPLICATIONS", "/OCTACT_RELAUNCH=1", "/OCTACT_INSTANCE=" + dir, "/OCTACT_PARENT=" + os.Getenv("OCTACT_TEST_OLD_PID")}) {
		return errors.New("incorrect setup arguments")
	}
	pid, err := strconv.Atoi(os.Getenv("OCTACT_TEST_OLD_PID"))
	if err != nil {
		return err
	}
	old, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(old)
	if err = os.WriteFile(filepath.Join(dir, "waiting"), nil, 0600); err != nil {
		return err
	}
	if result, err := syscall.WaitForSingleObject(old, 30000); err != nil || result != 0 {
		return errors.New("old process still running")
	}
	return os.WriteFile(filepath.Join(dir, "finished"), []byte("six arguments and process exit verified"), 0600)
}

func waitMarker(dir, name string) error {
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		if fail, err := os.ReadFile(filepath.Join(dir, "failed")); err == nil {
			return errors.New(string(fail))
		}
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return errors.New("missing " + name)
}

type upgradeHost struct {
	platform
	dir    string
	opened chan string
}

func (h upgradeHost) LaunchWindowsInstaller(path, hash string) error {
	if err := h.platform.LaunchWindowsInstaller(path, hash); err != nil {
		return err
	}
	// Ensure the test stub holds a real process handle before authorizing exit.
	return waitMarker(h.dir, "waiting")
}
func (h upgradeHost) OpenUpdateTarget(path string) error { h.opened <- path; return nil }

type upgradeSurface struct {
	webSurface
	messages chan string
	quit     chan struct{}
	host     upgradeHost
}

func (s *upgradeSurface) Deliver(value string) { s.messages <- value }
func (s *upgradeSurface) ForceQuit() {
	s.webSurface.ForceQuit()
	close(s.quit)
}
func (s *upgradeSurface) Run(ctx context.Context, html []byte, receive func(string)) error {
	// Use the real window procedure and quit message on the STA, without
	// displaying a WebView or taking focus from the user.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s.hwnd = workbenchWindow(800, 560)
	if s.hwnd == 0 {
		return errors.New("test window creation failed")
	}
	defer win("DestroyWindow", s.hwnd)
	restore := s.installFrame(s.trayEvent)
	if restore == nil {
		return errors.New("test window frame failed")
	}
	defer restore()
	s.tray.hidden = true
	var runtimeConfig struct {
		Config struct{ Token string }
		Nonce  string
	}
	if err := json.Unmarshal(html, &runtimeConfig); err != nil {
		return err
	}
	id := 0
	send := func(op string) {
		id++
		msg, _ := json.Marshal(map[string]any{"v": 1, "id": strconv.Itoa(id), "nonce": runtimeConfig.Nonce, "authorization": "Bearer " + runtimeConfig.Config.Token, "url": "window:" + op, "args": map[string]any{}})
		receive("A" + string(msg))
	}
	var status struct {
		State, Path, Directory string
		Limited                bool   `json:"immutable_unverified"`
		Started                bool   `json:"installer_started"`
		Downloaded             int64  `json:"downloaded_bytes"`
		Code                   string `json:"error_code"`
	}
	wait := func(state string, progress bool) error {
		timer := time.NewTimer(45 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-timer.C:
				return fmt.Errorf("missing %s, last state %s", state, status.State)
			case msg := <-s.messages:
				var packet struct {
					Nonce, Event string
					Result       json.RawMessage
					Error        *struct{ Code string }
				}
				if err := json.Unmarshal([]byte(msg), &packet); err != nil {
					return err
				}
				if packet.Nonce != runtimeConfig.Nonce {
					return errors.New("wrong nonce")
				}
				if packet.Error != nil {
					return errors.New(packet.Error.Code)
				}
				if packet.Event != "window:update" {
					continue
				}
				if err := json.Unmarshal(packet.Result, &status); err != nil {
					return err
				}
				if status.State == "error" && state != "error" {
					return errors.New(status.Code)
				}
				if status.State == state && (!progress || status.Downloaded > 0) {
					return nil
				}
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	send("update-status")
	send("update-check")
	if err := wait("available", false); err != nil {
		return err
	}
	if !status.Limited {
		return errors.New("missing limit warning")
	}
	send("open-release")
	select {
	case page := <-s.host.opened:
		if page != "https://github.com/Rowe1104/Octact/releases/tag/v9.8.7" {
			return errors.New(page)
		}
	case <-time.After(5 * time.Second):
		return errors.New("missing release page")
	}
	// Exercise the same authenticated bridge and isolated instance as the
	// installer. No real browser, login entry or installation is used.
	preference := func(op string, args map[string]any, auto, prompt bool) error {
		id++
		msg, _ := json.Marshal(map[string]any{"v": 1, "id": strconv.Itoa(id), "nonce": runtimeConfig.Nonce, "authorization": "Bearer " + runtimeConfig.Config.Token, "url": "window:" + op, "args": args})
		receive("A" + string(msg))
		deadline := time.After(5 * time.Second)
		for {
			select {
			case <-deadline:
				return errors.New("preferences timeout")
			case data := <-s.messages:
				var reply struct {
					ID     string
					Error  *struct{ Code string }
					Result struct {
						Revision uint64
						Auto     bool `json:"auto_check"`
						Prompt   bool `json:"update_prompt"`
						Activity string
					}
				}
				if err := json.Unmarshal([]byte(data), &reply); err != nil {
					return err
				}
				if reply.ID != strconv.Itoa(id) {
					continue
				}
				if reply.Error != nil {
					return errors.New(reply.Error.Code)
				}
				if reply.Result.Revision == 0 || reply.Result.Activity != "idle" || reply.Result.Auto != auto || reply.Result.Prompt != prompt {
					return fmt.Errorf("unexpected preferences for %s", op)
				}
				return nil
			}
		}
	}
	if err := preference("preferences-status", map[string]any{}, false, false); err != nil {
		return err
	}
	if err := preference("set-auto-check", map[string]any{"enabled": true}, true, true); err != nil {
		return err
	}
	if err := preference("snooze-update", map[string]any{"version": "v9.8.7"}, true, false); err != nil {
		return err
	}
	if err := preference("set-auto-check", map[string]any{"enabled": false}, false, false); err != nil {
		return err
	}
	send("update-download")
	if err := wait("downloading", true); err != nil {
		return err
	}
	send("update-cancel")
	if err := wait("error", false); err != nil {
		return err
	}
	files, err := os.ReadDir(filepath.Join(s.host.dir, "updates"))
	if err != nil || len(files) != 0 || status.Code != "ERR_CANCELLED" {
		return fmt.Errorf("cancellation %v %s %d", err, status.Code, len(files))
	}
	send("update-check")
	if err = wait("available", false); err != nil {
		return err
	}
	send("update-download")
	if err = wait("ready", false); err != nil {
		return err
	}
	if !status.Limited || filepath.Dir(status.Path) != filepath.Join(s.host.dir, "updates") {
		return errors.New("unexpected installer")
	}
	send("update-open-dir")
	select {
	case dir := <-s.host.opened:
		if dir != status.Directory {
			return errors.New(dir)
		}
	case <-time.After(5 * time.Second):
		return errors.New("missing folder")
	}
	send("update-install")
	if err = wait("installing", false); err != nil {
		return err
	}
	if status.Started {
		return errors.New("unexpected initial handoff")
	}
	if err = wait("installing", false); err != nil {
		return err
	}
	if !status.Started {
		return errors.New("missing successful handoff")
	}
	select {
	case <-s.quit:
		timer := time.AfterFunc(5*time.Second, func() { win("PostMessageW", s.hwnd, 0x8099, 0, 0) })
		defer timer.Stop()
		for {
			var msg nativeMessage
			rc := win("GetMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if rc == 0 && msg.kind == 0x12 {
				return nil
			}
			if int32(rc) <= 0 || msg.kind == 0x8099 {
				return errors.New("missing WM_QUIT")
			}
			win("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
		}
	case <-time.After(5 * time.Second):
		return errors.New("missing ForceQuit")
	}
}

// Terminate HTTPS only for the two test hosts on a loopback listener. Nothing
// is forwarded. The disposable certificate is trusted only by the child.
func mockRelease(t *testing.T, dir string, installer []byte) string {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"github.com", "api.github.com"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "test.der"), der, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	var attempts, lookups atomic.Int32
	asset := "Octact-desktop-v9.8.7-windows-" + runtime.GOARCH + "-Setup.exe"
	const base = "/Rowe1104/Octact/releases/"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || (r.Host != "github.com:443" && r.Host != "api.github.com:443") {
			w.WriteHeader(403)
			return
		}
		raw, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer raw.Close()
		raw.SetDeadline(time.Now().Add(time.Minute))
		fmt.Fprint(raw, "HTTP/1.1 200 OK\r\n\r\n")
		conn := tls.Server(raw, cfg)
		request, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil {
			return
		}
		defer request.Body.Close()
		switch request.URL.Path {
		case base + "latest":
			fmt.Fprint(conn, "HTTP/1.1 302 Found\r\nLocation: https://github.com/Rowe1104/Octact/releases/tag/v9.8.7\r\nContent-Length: 0\r\n\r\n")
		case "/repos/Rowe1104/Octact/releases/tags/v9.8.7":
			lookups.Add(1)
			fmt.Fprintf(conn, "HTTP/1.1 403 Forbidden\r\nX-RateLimit-Reset: %d\r\nContent-Length: 0\r\n\r\n", time.Now().Add(time.Hour).Unix())
		case base + "download/v9.8.7/SHA256SUMS":
			body := fmt.Sprintf("%x  %s\n", sha256.Sum256(installer), asset)
			fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
		case base + "download/v9.8.7/" + asset:
			fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n", len(installer))
			if attempts.Add(1) == 1 {
				conn.Write(installer[:8192])
				conn.Read(make([]byte, 1)) // cancellation closes the response
				return
			}
			conn.Write(installer)
		default:
			t.Errorf("unexpected release request %s", request.URL.Path)
		}
	}))
	t.Cleanup(func() {
		server.Close()
		if attempts.Load() != 2 || lookups.Load() != 1 {
			t.Errorf("attempts %d, metadata %d", attempts.Load(), lookups.Load())
		}
	})
	return server.URL
}

func TestDesktopUpgrade(t *testing.T) {
	if dir := os.Getenv("OCTACT_TEST_UPGRADE"); dir != "" {
		der, err := os.ReadFile(filepath.Join(dir, "test.der"))
		if err != nil {
			t.Fatal(err)
		}
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		roots := x509.NewCertPool()
		roots.AddCert(cert)
		x509.SetFallbackRoots(roots)
		t.Setenv("OCTACT_TEST_OLD_PID", strconv.Itoa(os.Getpid()))
		html := []byte(`{"nonce":"OCTACT_DOCUMENT_TOKEN","config":OCTACT_RUNTIME_CONFIG}`)
		if err = os.WriteFile(filepath.Join(dir, "workbench.html"), html, 0600); err != nil {
			t.Fatal(err)
		}
		app.DesktopHash = fmt.Sprintf("%x", sha256.Sum256(html))
		h := upgradeHost{platform{}, dir, make(chan string, 2)}
		frame := &upgradeSurface{host: h, messages: make(chan string, 256), quit: make(chan struct{})}
		if err = app.Desktop(h, frame, dir, dir); err != nil {
			t.Fatal(err)
		}
		if _, err = os.Stat(filepath.Join(dir, "runtime.json")); !os.IsNotExist(err) {
			t.Fatal("runtime not removed")
		}
		lock, err := h.Lock(filepath.Join(dir, "node.lock"))
		if err != nil {
			t.Fatal(err)
		}
		lock.Close()
		exe, _ := os.Executable()
		guard, err := h.UpdateLock(exe, true)
		if err != nil {
			t.Fatal(err)
		}
		guard.Close()
		return
	}
	dir := filepath.Join(t.TempDir(), "更新 & test")
	updatetest.DesktopInstance(t, platform{}, dir)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	proxy := mockRelease(t, dir, payload)
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestDesktopUpgrade$", "-test.v")
	cmd.Env = append(os.Environ(), "OCTACT_TEST_UPGRADE="+dir, "GODEBUG=x509usefallbackroots=1", "HTTPS_PROXY="+proxy, "https_proxy="+proxy, "NO_PROXY=", "no_proxy=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("old desktop: %v %s", err, out)
	}
	if err = waitMarker(dir, "finished"); err != nil {
		t.Fatal(err)
	}
}
