package update

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestDesktopOnlyChecksPairedRelease(t *testing.T) {
	stable, _ := fixture("v0.2.0", []byte("data"))
	stable.Commit = strings.Repeat("a", 40)
	desktop := stable
	desktop.Tag = "desktop-" + stable.Tag
	desktop.Assets = nil
	for _, name := range []string{"SHA256SUMS", "Octact-source-v0.2.0.zip", "Octact-desktop-v0.2.0-windows-amd64.zip", "Octact-desktop-v0.2.0-linux-amd64.tar.gz", "Octact-desktop-v0.2.0-linux-arm64.tar.gz", "Octact-desktop-v0.2.0-darwin-amd64.tar.gz", "Octact-desktop-v0.2.0-darwin-arm64.tar.gz"} {
		desktop.Assets = append(desktop.Assets, asset{name, "uploaded", 4, "sha256:" + digest([]byte("data")), downloads + desktop.Tag + "/" + name})
	}
	c := github()
	c.Transport = transport(func(req *http.Request) (*http.Response, error) {
		var v release
		switch req.URL.String() {
		case latest:
			v = stable
		case desktopTags + stable.Tag:
			v = desktop
		default:
			t.Fatal("unexpected download")
		}
		b, _ := json.Marshal(v)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, nil
	})
	for _, version := range []string{"dev", "v0.1.0", "v0.2.0"} {
		msg, e := desktopCheck(t.Context(), c, version, "windows", "amd64")
		if e != nil || strings.Contains(msg, "apply") || strings.Contains(msg, "/tag/desktop-v0.2.0") != (version != "v0.2.0") {
			t.Fatal(msg, e)
		}
	}
	if _, e := desktopCheck(t.Context(), c, "dev", "windows", "arm64"); e == nil {
		t.Fatal("unsupported desktop")
	}
	for _, change := range []func(*release){
		func(r *release) { r.Commit = "wrong" }, func(r *release) { r.Tag = stable.Tag }, func(r *release) { r.Immutable = false },
		func(r *release) { r.Assets = r.Assets[:6] }, func(r *release) { r.Assets[1] = r.Assets[0] },
		func(r *release) { r.Assets[0].URL += "?x" }, func(r *release) { r.Assets[1].Digest = "wrong" },
	} {
		saved := desktop
		desktop.Assets = append([]asset(nil), desktop.Assets...)
		change(&desktop)
		if _, e := desktopCheck(t.Context(), c, "dev", "linux", "arm64"); e == nil {
			t.Fatal("accepted invalid release")
		}
		desktop = saved
	}
	stable.Assets = append(stable.Assets, desktop.Assets[1])
	if _, e := stable.catalog(); e == nil {
		t.Fatal("extra desktop asset on portable")
	}
	for _, op := range []string{"apply", "dialog", "recover", "rollback", "check extra"} {
		if Desktop(context.Background(), nil, "v0.2.0", strings.Fields(op), io.Discard, io.Discard) != 50 {
			t.Fatal(op)
		}
	}
}
