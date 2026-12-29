package update

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func fixture(tag string, data []byte) (release, map[string][]byte) {
	no := false
	r := release{Tag: tag, Body: "变更说明", Immutable: true, Draft: &no, Prerelease: &no}
	blobs := map[string][]byte{}
	var lines []string
	for _, os := range []string{"linux", "windows"} {
		for _, arch := range []string{"amd64", "arm64"} {
			name := archiveName(tag, os, arch)
			blobs[name] = data
			lines = append(lines, digest(data)+"  "+name+"\n")
		}
	}
	for _, name := range []string{"Octact-source-" + tag + ".zip", desktopName(tag, "linux", "amd64"), desktopName(tag, "linux", "arm64"), desktopName(tag, "windows", "amd64"), desktopName(tag, "windows", "arm64")} {
		blobs[name] = data
		lines = append(lines, digest(data)+"  "+name+"\n")
	}
	slices.Sort(lines)
	blobs[sums] = []byte(strings.Join(lines, ""))
	for k, v := range blobs {
		r.Assets = append(r.Assets, asset{k, "uploaded", int64(len(v)), "sha256:" + digest(v), downloads + tag + "/" + k})
	}
	return r, blobs
}
func TestRelease(t *testing.T) {
	for _, bad := range []string{"dev", "v1", "1.0.0", "v01.0.0", "v2.0.0-rc", "v1.0.0+dev", "v1.0.0\n", "v999999999999999999999.0.0"} {
		if _, e := compare(bad, "v1.0.0"); e == nil {
			t.Fatal(bad)
		}
	}
	for i, v := range []string{"v0.9.99", "v0.10.0", "v1.0.0"} {
		if n, e := compare(v, "v0.10.0"); e != nil || n != i-1 {
			t.Fatal(n, e)
		}
	}
	yes := true
	for i, change := range []func(*release){
		func(r *release) { r.Immutable = false }, func(r *release) { r.Draft = &yes }, func(r *release) { r.Prerelease = &yes }, func(r *release) { r.Draft = nil },
		func(r *release) { r.Assets[0].URL += "?x" }, func(r *release) { r.Assets[0].Digest = "" }, func(r *release) { r.Assets[1] = r.Assets[0] }, func(r *release) { r.Assets = r.Assets[:len(r.Assets)-1] },
		func(r *release) { r.Assets[0].Size = maxArchive + 1 }, func(r *release) { r.Assets[0].State = "open" }, func(r *release) { r.Tag = "v1.0.1" },
	} {
		r, _ := fixture("v1.0.0", []byte("ok"))
		change(&r)
		if _, e := r.catalog(); e == nil {
			t.Fatal(i)
		}
	}
	if strings.Contains(notes("a\x1b\r\u202eb"), "\x1b") || notes("a\x1b\r\u202eb") != "ab" {
		t.Fatal("terminal escape")
	}
}
func latestRedirect(tag string) *http.Response {
	return &http.Response{StatusCode: 302, Header: http.Header{"Location": {tagURL + tag}}, Body: http.NoBody}
}
func TestInstallerDownload(t *testing.T) {
	r, blobs := fixture("v1.0.0", []byte("installer"))
	client := github()
	client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		b := blobs[strings.TrimPrefix(req.URL.String(), downloads+r.Tag+"/")]
		if req.URL.String() == releases+"latest" {
			return latestRedirect(r.Tag), nil
		}
		if req.URL.String() == tagsAPI+r.Tag {
			b, _ = json.Marshal(r)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, nil
	})
	for _, test := range []struct{ kind, system, arch, name string }{
		{"cli", "windows", "amd64", "Octact-cli-v1.0.0-windows-amd64-Setup.exe"},
		{"desktop", "linux", "arm64", "Octact-desktop-v1.0.0-linux-arm64.deb"},
	} {
		dir := t.TempDir()
		get := func() error {
			_, err := installerUpdate(t.Context(), client, "dev", test.system, test.arch, test.kind, dir)
			return err
		}
		if err := get(); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, test.name)
		if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, blobs[test.name]) {
			t.Fatal("installer mismatch", err)
		}
		if !os.IsExist(get()) {
			t.Fatal("must not overwrite")
		}
	}
	r.Assets[0].Name = "octact_v1.0.0_linux_amd64.tar.gz"
	if _, err := r.catalog(); err == nil {
		t.Fatal("portable release accepted")
	}
}

func TestGitHub(t *testing.T) {
	r, blobs := fixture("v1.0.0", []byte("archive"))
	calls := 0
	client := github()
	client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		calls++
		var b []byte
		if req.URL.String() == latest {
			b, _ = json.Marshal(r)
		} else {
			b = blobs[strings.TrimPrefix(req.URL.String(), downloads+r.Tag+"/")]
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, nil
	})
	c := command{current: "v1.0.0", client: client, show: func(string) {}, confirm: func(string, string) bool { return false }}
	if e := c.execute(t.Context(), "apply", ""); e != nil || calls != 1 {
		t.Fatal(e, calls)
	}
	c.current = "v0.1.0"
	if e := c.execute(t.Context(), "apply", ""); e != errCancelled || calls != 2 {
		t.Fatal(e, calls)
	}
	c.current = "v2.0.0"
	if e := c.execute(t.Context(), "apply", ""); e != errInvalid || calls != 3 {
		t.Fatal(e, calls)
	}
	if _, e := fetch(t.Context(), client, r, "linux", "amd64"); e != nil {
		t.Fatal(e)
	}
	blobs[archiveName(r.Tag, "linux", "amd64")] = []byte("corrupt")
	if _, e := fetch(t.Context(), client, r, "linux", "amd64"); e != errInvalid {
		t.Fatal(e)
	}
	blobs[sums][1] ^= 1
	if _, e := fetch(t.Context(), client, r, "windows", "amd64"); e != errInvalid {
		t.Fatal(e)
	}
	for i := range r.Assets {
		if r.Assets[i].Name == sums {
			r.Assets[i].Digest = "sha256:" + digest(blobs[sums])
		}
	}
	if _, e := fetch(t.Context(), client, r, "windows", "amd64"); e != errInvalid {
		t.Fatal(e)
	}
	for code, want := range map[int]error{403: errLimited, 429: errLimited, 404: errAbsent, 500: errOffline, 0: errTimedOut, -1: errOffline} {
		client.Transport = transport(func(*http.Request) (*http.Response, error) {
			if code == 0 {
				return nil, context.DeadlineExceeded
			}
			if code < 0 {
				return nil, errors.New("offline")
			}
			return &http.Response{StatusCode: code, Body: http.NoBody}, nil
		})
		if _, e := check(t.Context(), client); e != want {
			t.Fatal(code, e)
		}
	}
}

func TestRedirect(t *testing.T) {
	mk := func(s string) *http.Request {
		u, e := url.Parse(s)
		if e != nil {
			t.Fatal(e)
		}
		return &http.Request{URL: u}
	}
	good := "https://release-assets.githubusercontent.com/github-production-release-asset/123/abcd-123?sig=xyz"
	via := []*http.Request{mk(downloads + "v1.0.0/" + sums)}
	if redirect(mk(good), via) != nil || redirect(mk(strings.Replace(good, "release-assets.", "objects.", 1)), via) != nil {
		t.Fatal("CDN")
	}
	for _, bad := range []string{strings.Replace(good, "https", "http", 1), strings.Replace(good, ".com/", ".com.evil/", 1), strings.Replace(good, "//", "//user@", 1), good + "#test", "https://release-assets.githubusercontent.com/other", latest} {
		if redirect(mk(bad), via) == nil {
			t.Fatal(bad)
		}
	}
	if redirect(mk(good), []*http.Request{mk(latest)}) == nil || redirect(mk(good), append(via, mk(good))) == nil {
		t.Fatal("redirect chain")
	}
}
func TestStrictLines(t *testing.T) {
	line := fmt.Sprintf("%064d  a\n", 0)
	for _, b := range []string{"", line + line, line + "\n", line[:len(line)-1], strings.Replace(line, "  ", " ", 1), strings.Replace(line, "\n", "\r\n", 1) + line, "\ufeff" + line} {
		if _, e := parse([]byte(b)); e == nil {
			t.Fatal(b)
		}
	}
}
