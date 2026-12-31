package update

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testHost struct {
	*memoryHost
	system   string
	launched int
	proxy    *url.URL
}

func (h *testHost) Target() (string, string)                                { return h.system, "amd64" }
func (*testHost) ReadSecretLine(context.Context, string) ([]byte, error)    { panic("unexpected prompt") }
func (h *testHost) LaunchWindowsInstaller(path, sha string) error           { h.launched++; return nil }
func (h *testHost) UpdateProxy(context.Context, *url.URL) (*url.URL, error) { return h.proxy, nil }

func response(code int, b []byte) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(b)), Header: make(http.Header), ContentLength: int64(len(b))}
}

func TestEnvironmentProxyWins(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:8123")
	t.Setenv("NO_PROXY", "api.github.com")
	host := &testHost{}
	host.proxy, _ = url.Parse("http://127.0.0.1:7890")
	proxy := proxyFor(host)
	r, _ := http.NewRequest("GET", releases+"latest", nil)
	if got, err := proxy(r); err != nil || got == nil || got.Port() != "8123" {
		t.Fatal("env proxy", err)
	}
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:8124")
	if got, err := proxy(r); err != nil || got == nil || got.Port() != "8124" {
		t.Fatal("stale proxy", got, err)
	}
	r, _ = http.NewRequest("GET", tagsAPI+"v1.0.0", nil)
	if got, err := proxy(r); err != nil || got != nil {
		t.Fatal("bypass", err)
	}
	// Use the scheme without an environment proxy to exercise successive
	// system settings through the same Transport.Proxy closure.
	r, _ = http.NewRequest("GET", "http://github.com", nil)
	if got, err := proxy(r); err != nil || got != host.proxy {
		t.Fatal("system", err)
	}
	host.proxy = nil
	if got, err := proxy(r); err != nil || got != nil {
		t.Fatal("direct after toggle", err)
	}
}

func TestProbeNoAPI(t *testing.T) {
	for current, want := range map[string]string{"v1.2.0": "up_to_date", "v1.10.0": "ahead"} {
		calls := 0
		q := lookup{kind: "desktop", system: "linux", arch: "arm64", client: github()}
		q.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.String() != releases+"latest" {
				t.Fatal("probe touched API")
			}
			return latestRedirect("v1.2.0"), nil
		})
		s, err := q.check(t.Context(), current, false)
		if err != nil || s.State != want || calls != 1 {
			t.Fatal(s, err, calls)
		}
	}
	for _, location := range []string{"https://github.com/other/repo/releases/tag/v1.0.0", tagURL + "v1.0.0-rc", tagURL + "v1.0.0?x", tagURL + "v1.0.0#test"} {
		c := github()
		c.Transport = transport(func(r *http.Request) (*http.Response, error) {
			res := latestRedirect("")
			res.Header.Set("Location", location)
			return res, nil
		})
		if _, err := probeTag(t.Context(), c); err == nil {
			t.Fatal(location)
		}
	}
}

func TestETagAndFlexibleAssets(t *testing.T) {
	r, blobs := fixture("v1.0.0", []byte("ok"))
	q := lookup{kind: "desktop", system: "windows", arch: "amd64", client: github()}
	name := desktopName(r.Tag, q.system, q.arch)
	items, _ := r.catalog()
	r.Assets = []asset{items[sums], items[name], {Name: "future.txt"}}
	calls := 0
	q.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case releases + "latest":
			return latestRedirect(r.Tag), nil
		case tagsAPI + r.Tag:
			calls++
			if calls == 2 {
				if req.Header.Get("If-None-Match") != "test-tag" {
					t.Fatal("missing ETag")
				}
				return response(304, nil), nil
			}
			b, _ := json.Marshal(r)
			res := response(200, b)
			res.Header.Set("ETag", "test-tag")
			return res, nil
		case downloads + r.Tag + "/" + sums:
			return response(200, blobs[sums]), nil
		}
		t.Fatal("unexpected request")
		return nil, nil
	})
	for range 2 {
		s, err := q.check(t.Context(), "dev", false)
		if err != nil || s.ReleaseNotes != "变更说明" || s.SHA256 != digest([]byte("ok")) || s.ImmutableUnverified {
			t.Fatal(s, err)
		}
	}
	if calls != 2 {
		t.Fatal(calls)
	}
	r.Immutable = false
	if _, err := q.check(t.Context(), "dev", false); err != errInvalid {
		t.Fatal(err)
	}
	r.Immutable = true
	blobs[sums][0] ^= 1
	if _, err := q.check(t.Context(), "dev", false); err != errHash {
		t.Fatal(err)
	}
}

func await(t *testing.T, events <-chan Status, want string) Status {
	t.Helper()
	timeout := time.After(15 * time.Second)
	for {
		select {
		case s := <-events:
			if s.State == want && (want != "installing" || s.InstallerStarted) {
				return s
			}
			if s.State == "error" {
				t.Fatal(s.ErrorCode, s.Message)
			}
		case <-timeout:
			t.Fatal("missing", want)
		}
	}
}

func TestLimitFallbackManager(t *testing.T) {
	for _, code := range []int{403, 429} {
		host := &testHost{system: "windows"}
		if code == 429 {
			host.system = "linux"
		}
		events := make(chan Status, 32)
		m := NewManager(host, "v0.1.0", t.TempDir(), func(s Status) { events <- s })
		tag := "v2.0.0"
		name := desktopName(tag, host.system, "amd64")
		payload := bytes.Repeat([]byte("installer"), 8000)
		reset := time.Now().Add(time.Hour).Unix()
		apiCalls, downloadsCount := 0, 0
		m.lookup.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
			switch req.URL.String() {
			case releases + "latest":
				return latestRedirect(tag), nil
			case tagsAPI + tag:
				apiCalls++
				res := response(code, nil)
				res.Header.Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
				return res, nil
			case downloads + tag + "/" + sums:
				return response(200, []byte(digest(payload)+"  "+name+"\n")), nil
			case downloads + tag + "/" + name:
				downloadsCount++
				var compressed bytes.Buffer
				w := gzip.NewWriter(&compressed)
				w.Write(payload)
				w.Close()
				res := response(200, compressed.Bytes())
				res.Header.Set("Content-Encoding", "gzip")
				return res, nil
			}
			return nil, errInvalid
		})
		for range 2 {
			if err := m.Check(t.Context()); err != nil {
				t.Fatal(err)
			}
			a := await(t, events, "available")
			if !a.ImmutableUnverified || a.RateLimitReset != reset || !strings.Contains(a.Message, "限流") {
				t.Fatal(a)
			}
			if err := m.Download(t.Context()); err != nil {
				t.Fatal(err)
			}
			ready := await(t, events, "ready")
			if !filepath.IsAbs(ready.Path) || ready.AssetName != name || ready.Percent != 100 || ready.DownloadedBytes != int64(len(payload)) || !strings.Contains(ready.Message, "已通过 SHA-256 校验") {
				t.Fatal(ready)
			}
			if host.system == "linux" && (ready.Command != "sudo apt install ./"+name || ready.Directory != filepath.Dir(ready.Path)) {
				t.Fatal(ready)
			}
		}
		if apiCalls != 1 || downloadsCount != 1 {
			t.Fatal("cooldown/cache", apiCalls, downloadsCount)
		}
		if host.system == "windows" {
			if err := m.Install(t.Context()); err != nil {
				t.Fatal(err)
			}
			await(t, events, "installing")
			if host.launched != 1 || m.Install(t.Context()) != errBusy {
				t.Fatal("installer replay")
			}
		}
	}
}

type blockingReader struct {
	ctx   context.Context
	first bool
}

func (b *blockingReader) Read(p []byte) (int, error) {
	if !b.first {
		b.first = true
		return copy(p, []byte("chunk")), nil
	}
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func TestCancelProgressAndCleanup(t *testing.T) {
	events := make(chan Status, 8)
	m := NewManager(&testHost{system: "windows"}, "dev", t.TempDir(), func(s Status) { events <- s })
	m.status = Status{State: "available", Latest: "v1.0.0", AssetName: desktopName("v1.0.0", "windows", "amd64"), TotalBytes: 10, SHA256: digest([]byte("chunkchunk"))}
	m.lookup.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(&blockingReader{ctx: req.Context()})}, nil
	})
	if err := m.Download(t.Context()); err != nil {
		t.Fatal(err)
	}
	await(t, events, "downloading")
	s := await(t, events, "downloading")
	if s.DownloadedBytes != 5 || s.TotalBytes != 10 || s.Percent != 50 || s.BytesPerSec <= 0 || m.Check(t.Context()) != errBusy {
		t.Fatal(s)
	}
	m.Cancel()
	if got := await(t, events, "error"); got.ErrorCode != "ERR_CANCELLED" {
		t.Fatal(got)
	}
	if entries, err := os.ReadDir(m.dir); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestInstallerTamperingAndErrors(t *testing.T) {
	host := &testHost{system: "windows"}
	m := NewManager(host, "dev", t.TempDir(), nil)
	s := Status{Latest: "v1.0.0", AssetName: desktopName("v1.0.0", "windows", "amd64"), TotalBytes: 4, SHA256: digest([]byte("good"))}
	s.Path = filepath.Join(m.dir, s.AssetName)
	c := github()
	c.Transport = transport(func(*http.Request) (*http.Response, error) { return response(200, []byte("evil")), nil })
	if _, err := saveInstaller(t.Context(), c, m.dir, s, true, nil); err != errHash {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Path + ".part"); !os.IsNotExist(err) {
		t.Fatal("partial file")
	}
	if err := os.WriteFile(s.Path, []byte("evil"), 0600); err != nil {
		t.Fatal(err)
	}
	if m.launch(t.Context(), s) != errHash || host.launched != 0 {
		t.Fatal("tampered installer")
	}
	if _, err := saveInstaller(t.Context(), c, s.Path, s, true, nil); err != errDisk {
		t.Fatal("disk", err)
	}
	for _, code := range []int{403, 429} {
		c.Transport = transport(func(*http.Request) (*http.Response, error) { return response(code, nil), nil })
		if _, err := probeTag(t.Context(), c); !errors.Is(err, errLimited) {
			t.Fatal("limit", err)
		}
	}
	if networkError(t.Context(), errors.New("offline")) != errOffline || networkError(t.Context(), errProxy) != errProxy {
		t.Fatal("classification")
	}
}

func TestShutdownDuringTransfer(t *testing.T) {
	events := make(chan Status, 8)
	m := NewManager(&testHost{system: "windows"}, "dev", t.TempDir(), func(s Status) { events <- s })
	m.status = Status{State: "available", Latest: "v1.0.0", AssetName: desktopName("v1.0.0", "windows", "amd64"), TotalBytes: 10, SHA256: digest([]byte("chunkchunk"))}
	m.lookup.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(&blockingReader{ctx: r.Context()}), ContentLength: 10}, nil
	})
	if err := m.Download(t.Context()); err != nil {
		t.Fatal(err)
	}
	start := await(t, events, "downloading")
	progress := await(t, events, "downloading")
	if progress.Revision <= start.Revision {
		t.Fatal("non-monotonic progress")
	}
	if err := m.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m.Status().ErrorCode != "ERR_CANCELLED" || m.Check(t.Context()) != errBusy {
		t.Fatal(m.Status())
	}
	if entries, err := os.ReadDir(m.dir); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestWaitForIdleCancelConsentAndSingleHandoff(t *testing.T) {
	host := &testHost{system: "windows"}
	events := make(chan Status, 64)
	dir := t.TempDir()
	name := desktopName("v1.2.3", "windows", "amd64")
	path := filepath.Join(dir, name)
	data := []byte("local test")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	m := NewManager(host, "v1.2.2", dir, func(s Status) { events <- s })
	m.status = Status{State: "ready", Current: "v1.2.2", Latest: "v1.2.3", AssetName: name, Path: path, SHA256: digest(data), TotalBytes: int64(len(data))}
	// The desktop waiting path must not reserve the immediate gate too.
	m.SetInstallGate(func() (func(), bool) {
		t.Fatal("double install reservation")
		return nil, false
	})
	var idle, changed atomic.Bool
	var released atomic.Int32
	start := func() error {
		return m.InstallWhenIdle(t.Context(), func() (bool, bool) { return idle.Load(), changed.Load() }, func() { released.Add(1) })
	}
	if err := start(); err != nil {
		t.Fatal(err)
	}
	await(t, events, "waiting")
	if err := m.Automatic(t.Context(), m.LastCheck().Revision); err != errBusy {
		t.Fatal("automatic check displaced installation", err)
	}
	if err := start(); err != errBusy {
		t.Fatal("duplicate install", err)
	}
	m.Cancel()
	if s := await(t, events, "ready"); s.ErrorCode != "" || host.launched != 0 {
		t.Fatal("cancel")
	}
	changed.Store(true)
	if err := start(); err != nil {
		t.Fatal(err)
	}
	if s := await(t, events, "ready"); s.ErrorCode != "ERR_UPDATE_PEERS" || host.launched != 0 {
		t.Fatal("new peer")
	}
	changed.Store(false)
	if err := start(); err != nil {
		t.Fatal(err)
	}
	await(t, events, "waiting")
	idle.Store(true)
	await(t, events, "installing")
	if host.launched != 1 || released.Load() != 0 {
		t.Fatal("unexpected handoff count", host.launched)
	}
}

func TestWaitFailureRestoresAdmission(t *testing.T) {
	host := &testHost{system: "windows"}
	events := make(chan Status, 8)
	m := NewManager(host, "v1.0.0", t.TempDir(), func(s Status) { events <- s })
	m.status = Status{State: "ready", Latest: "v1.1.0", Path: "missing"}
	var released atomic.Int32
	if e := m.InstallWhenIdle(t.Context(), func() (bool, bool) { return true, false }, func() { released.Add(1) }); e != nil {
		t.Fatal(e)
	}
	await(t, events, "error")
	if released.Load() != 1 || host.launched != 0 {
		t.Fatal("failed verification did not reopen admission")
	}
}
