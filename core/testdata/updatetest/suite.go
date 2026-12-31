// Package updatetest runs the same offline transaction against each native
// launcher. It uses an in-memory HTTP transport, never a listening socket.
package updatetest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"octact/core/internal/update"
	"octact/core/testdata/updatefixture"
)

const (
	oldTag  = "v0.1.0"
	newTag  = "v0.2.0"
	pending = ".octact-pending"
)

func installDir(t *testing.T) string {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(parent, "便携 & # 🐙")
	// The runner's parent and umask need not be private. Make each directory
	// owned by this fixture private, without chmod on the runner's temp root.
	for _, child := range []string{"", "desktop", "desktop/assets"} {
		name := filepath.Join(dir, child)
		if e := os.Mkdir(name, 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.Chmod(name, 0700); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

func mustDeny(t *testing.T, n update.Native, image string, exclusive bool) {
	t.Helper()
	if f, e := n.UpdateLock(image, exclusive); e == nil {
		f.Close()
		t.Fatalf("unexpected lock on %s exclusive=%t", image, exclusive)
	}
}

type handoff struct {
	update.Native
	beforeLock func()
}

func (h handoff) UpdateLock(name string, exclusive bool) (*os.File, error) {
	h.beforeLock()
	return h.Native.UpdateLock(name, exclusive)
}

// The caller looked up the image while the tree was complete. Finish a
// writer's marker/manifest moves, then simulate writer exit before the
// shared lock is granted. This must never admit a runtime without a lock.
func interruptedStartup(t *testing.T, n update.Native, image string) {
	dir := filepath.Dir(image)
	marker := filepath.Join(dir, pending)
	manifest := filepath.Join(dir, updatefixture.Manifest)
	if e := os.WriteFile(manifest, []byte("old"), 0600); e != nil {
		t.Fatal(e)
	}
	h := handoff{n, func() {
		writer, e := n.UpdateLock(image, true)
		if e != nil {
			t.Fatal(e)
		}
		defer writer.Close()
		if e = os.WriteFile(marker, []byte("incomplete"), 0600); e != nil {
			t.Fatal(e)
		}
		if e = os.Rename(manifest, manifest+".old"); e != nil {
			t.Fatal(e)
		}
	}}
	if f, e := update.GuardImage(h, image); f != nil || e == nil || !strings.Contains(e.Error(), "ERR_UPDATE_PENDING") {
		t.Fatal("unprotected startup", f, e)
	}
	writer, e := n.UpdateLock(image, true)
	if e != nil {
		t.Fatal("leaked shared lock", e)
	}
	writer.Close()
	if e = os.Remove(marker); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(marker, 0700); e != nil {
		t.Fatal(e)
	}
	if f, e := update.GuardImage(n, image); f != nil || e == nil ||
		!strings.Contains(e.Error(), "安装完成") || !strings.Contains(update.DialogError(e, "en-US").Error(), "Setup") {
		t.Fatal("missing Setup guard", f, e)
	}
	if e = os.Remove(marker); e != nil {
		t.Fatal(e)
	}
}

func FileOperations(t *testing.T, n update.Native) {
	dir := installDir(t)
	a, b := filepath.Join(dir, "first"), filepath.Join(dir, "other")
	for _, name := range []string{a, b} {
		if e := os.WriteFile(name, []byte(name), 0600); e != nil {
			t.Fatal(e)
		}
	}
	interruptedStartup(t, n, a)
	first, e := update.GuardImage(n, a)
	if e != nil || first == nil {
		t.Fatal("missing manifest must still pin the image", e)
	}
	defer first.Close()
	second, e := n.UpdateLock(a, false)
	if e != nil {
		t.Fatal(e)
	}
	mustDeny(t, n, a, true)
	second.Close()
	first.Close()
	writer, e := n.UpdateLock(a, true)
	if e != nil {
		t.Fatal(e)
	}
	defer writer.Close()
	mustDeny(t, n, a, true)
	mustDeny(t, n, a, false)
	if !n.UpdateSafe(writer) {
		t.Fatal("regular file")
	}
	if e = os.Link(a, filepath.Join(dir, "alias")); e != nil {
		t.Fatal(e)
	}
	if n.UpdateSafe(writer) {
		t.Fatal("accepted hardlink")
	}
	writer.Close()
	if e = os.Remove(filepath.Join(dir, "alias")); e != nil {
		t.Fatal(e)
	}
	d, e := os.Open(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	if e = n.UpdateMove(d, "first", d, "other"); e == nil {
		t.Fatal("overwrote existing file")
	}
	for _, name := range []string{a, b} {
		if data, e := os.ReadFile(name); e != nil || string(data) != name {
			t.Fatal("collision changed data", e)
		}
	}
	if e = n.UpdateMove(d, "first", d, "renamed"); e != nil {
		t.Fatal(e)
	}
	if runtime.GOOS != "windows" {
		if e = os.Chmod(b, 0660); e != nil {
			t.Fatal(e)
		}
		f, e := os.Open(b)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		if n.UpdateSafe(f) {
			t.Fatal("group-writable file")
		}
		if e = os.Chmod(dir, 0770); e != nil {
			t.Fatal(e)
		}
		if n.UpdateSafe(d) {
			t.Fatal("group-writable directory")
		}
		alias := filepath.Join(dir, "link")
		if e = os.Symlink(b, alias); e != nil {
			t.Fatal(e)
		}
		mustDeny(t, n, alias, true)
	} else {
		// An open handle without DELETE sharing must veto the native move.
		f, e := os.Open(b)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		if e = n.UpdateMove(d, "other", d, "locked"); e == nil {
			t.Fatal("moved a locked file")
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mock(t *testing.T, data []byte, ready func()) *http.Client {
	const base = "https://github.com/Rowe1104/Octact/releases/download/" + newTag + "/"
	payload := map[string][]byte{}
	var assets []map[string]any
	add := func(name string, b []byte) {
		payload[base+name] = b
		assets = append(assets, map[string]any{"name": name, "state": "uploaded", "size": len(b), "digest": fmt.Sprintf("sha256:%x", sha256.Sum256(b)), "browser_download_url": base + name})
	}
	var sums strings.Builder
	for _, system := range []string{"linux", "windows"} {
		ext := ".deb"
		if system == "windows" {
			ext = "-Setup.exe"
		}
		for _, arch := range []string{"amd64", "arm64"} {
			name := "Octact-cli-" + newTag + "-" + system + "-" + arch + ext
			b := []byte(name)
			if system == runtime.GOOS && arch == runtime.GOARCH {
				b = data
			}
			fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(b), name)
			add(name, b)
		}
	}
	for _, name := range []string{"Octact-desktop-" + newTag + "-linux-amd64.deb", "Octact-desktop-" + newTag + "-linux-arm64.deb", "Octact-desktop-" + newTag + "-windows-amd64-Setup.exe", "Octact-desktop-" + newTag + "-windows-arm64-Setup.exe", "Octact-source-" + newTag + ".zip"} {
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256([]byte(name)), name)
		add(name, []byte(name))
	}
	add("SHA256SUMS", []byte(sums.String()))
	meta, e := json.Marshal(map[string]any{"tag_name": newTag, "draft": false, "prerelease": false, "immutable": true, "assets": assets})
	if e != nil {
		t.Fatal(e)
	}
	payload["https://api.github.com/repos/Rowe1104/Octact/releases/latest"] = meta
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		ready()
		b, ok := payload[r.URL.String()]
		if !ok || r.Method != "GET" {
			return nil, fmt.Errorf("unexpected request %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, nil
	})}
}

type observer struct {
	update.Host
	confirm func(string)
	moved   func(string, string)
}

func (h *observer) ReadSecretLine(_ context.Context, prompt string) ([]byte, error) {
	tag := oldTag
	if strings.Contains(prompt, "输入 "+newTag+" 确认") {
		tag = newTag
	}
	h.confirm(tag)
	return []byte(tag + "\n"), nil
}
func (h *observer) UpdateMove(from *os.File, src string, to *os.File, dst string) error {
	if e := h.Host.UpdateMove(from, src, to, dst); e != nil {
		return e
	}
	h.moved(filepath.Join(from.Name(), src), filepath.Join(to.Name(), dst))
	return nil
}
func (h *observer) PinUpdateImage(image string) (func(), error) {
	if p, ok := h.Host.(interface{ PinUpdateImage(string) (func(), error) }); ok {
		return p.PinUpdateImage(image)
	}
	return func() {}, nil
}
func (h *observer) UpdateDirectory(dir string) string {
	if p, ok := h.Host.(interface{ UpdateDirectory(string) string }); ok {
		return p.UpdateDirectory(dir)
	}
	return dir
}

func Transaction(t *testing.T, n update.Host) {
	dir := installDir(t)
	exe := "octact"
	if runtime.GOOS == "windows" {
		exe = "octact-cli.exe"
	}
	image := filepath.Join(dir, exe)
	root := filepath.Join("..", "..")
	old := updatefixture.Sample(exe, "before")
	old[exe] = updatefixture.Build(t, root, image, oldTag)
	if e := os.Chmod(image, 0700); e != nil {
		t.Fatal(e)
	}
	updatefixture.Sign(old)
	for name, b := range old {
		if name == exe {
			continue
		}
		if e := os.WriteFile(filepath.Join(dir, name), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	local := filepath.Join(dir, "local.db")
	if e := os.WriteFile(local, []byte("untouched"), 0600); e != nil {
		t.Fatal(e)
	}
	next := updatefixture.Sample(exe, "after")
	next[exe] = updatefixture.Build(t, root, filepath.Join(installDir(t), exe), newTag)
	updatefixture.Sign(next)
	verify := func(tag string, want map[string][]byte) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), image, "version")
		if out, e := cmd.CombinedOutput(); e != nil || !strings.HasPrefix(string(out), "Octact "+tag+" ") {
			t.Fatal("version", e, string(out))
		}
		for name, b := range want {
			if got, e := os.ReadFile(filepath.Join(dir, name)); e != nil || !bytes.Equal(got, b) {
				t.Fatal(name, e)
			}
		}
		if b, e := os.ReadFile(local); e != nil || string(b) != "untouched" {
			t.Fatal("unmanaged", e)
		}
	}
	ready := func() {
		t.Helper()
		f, e := update.GuardImage(n, image)
		if e != nil || f == nil {
			t.Fatal("runtime blocked by prompt or download", e)
		}
		f.Close()
	}
	client := mock(t, updatefixture.Pack(t, runtime.GOOS, next, "", false), ready)
	h := &observer{Host: n, confirm: func(string) { ready() }}
	run := func(path, tag string, args ...string) (int, string) {
		var log bytes.Buffer
		l := update.Installation{Host: h, Image: path, Version: tag}
		rc := l.Run(t.Context(), client, args, &log, &log)
		return rc, log.String()
	}
	gap, published := false, false
	h.moved = func(src, dst string) {
		if filepath.Base(src) == updatefixture.Manifest && filepath.Base(filepath.Dir(dst)) == "old" {
			gap = true
			if _, e := os.Lstat(filepath.Join(dir, updatefixture.Manifest)); !os.IsNotExist(e) {
				t.Fatal("manifest still present", e)
			}
			if _, e := os.Stat(filepath.Join(dir, pending)); e != nil {
				t.Fatal(e)
			}
			if f, e := update.GuardImage(n, image); e == nil {
				f.Close()
				t.Fatal("admitted at manifest gap")
			}
			cmd := exec.CommandContext(t.Context(), image, "inspect", "--instance-dir", filepath.Join(dir, "private"))
			if b, e := cmd.CombinedOutput(); e == nil || !bytes.Contains(b, []byte("ERR_BUSY")) {
				t.Fatal("launcher bypass", string(b), e)
			}
		}
		if filepath.Base(dst) == exe && filepath.Base(filepath.Dir(src)) == "next" {
			published = true
			mustDeny(t, n, image, false)
			mustDeny(t, n, filepath.Join(dir, pending), true)
		}
	}
	// A reader that appears during confirmation must veto the final switch.
	var reader io.Closer
	h.confirm = func(string) {
		var e error
		reader, e = update.GuardImage(n, image)
		if e != nil {
			t.Fatal(e)
		}
	}
	if rc, out := run(image, oldTag, "apply"); rc == 0 || !strings.Contains(out, "ERR_BUSY") {
		t.Fatal(rc, out)
	}
	reader.Close()
	verify(oldTag, old)
	h.confirm = func(string) { ready() }
	rc, out := run(image, oldTag, "apply")
	if rc != 0 || !gap || !published {
		t.Fatal(rc, out, gap, published)
	}
	verify(newTag, next)
	fields := strings.Fields(out)
	token := fields[len(fields)-1]
	if rc, out = run(image, newTag, "rollback", token); rc != 0 {
		t.Fatal(rc, out)
	}
	verify(oldTag, old)
	// Unwind exactly between the two image moves. Deferred handle closes
	// model OS lock release on process exit, leaving real files for recovery.
	var saved string
	crash := new(int)
	h.moved = func(src, dst string) {
		if filepath.Base(src) == exe && filepath.Base(filepath.Dir(dst)) == "old" {
			saved = dst
			panic(crash)
		}
	}
	func() {
		defer func() {
			if v := recover(); v != crash {
				t.Fatalf("expected interruption, got %v", v)
			}
		}()
		run(image, oldTag, "apply")
	}()
	if _, e := os.Stat(image); !os.IsNotExist(e) {
		t.Fatal("expected image gap", e)
	}
	h.confirm = func(string) {
		f, e := n.UpdateLock(filepath.Join(dir, pending), true)
		if e != nil {
			t.Fatal("confirmation held marker", e)
		}
		f.Close()
	}
	recovered := false
	h.moved = func(src, dst string) {
		if filepath.Base(src) == exe && filepath.Base(filepath.Dir(src)) == "old" {
			recovered = true
			mustDeny(t, n, image, false)
			mustDeny(t, n, filepath.Join(dir, pending), true)
		}
	}
	held, e := n.UpdateLock(saved, false)
	if e != nil {
		t.Fatal(e)
	}
	if rc, out = run(saved, oldTag, "recover"); rc == 0 || !strings.Contains(out, "ERR_BUSY") {
		t.Fatal("recovery ignored reader", out)
	}
	held.Close()
	if rc, out = run(saved, oldTag, "recover"); rc != 0 || !recovered {
		t.Fatal(rc, out)
	}
	verify(oldTag, old)
	ready()
}
