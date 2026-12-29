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

func TestDesktopChecksUnifiedRelease(t *testing.T) {
	stable, blobs := fixture("v0.2.0", []byte("data"))
	c := github()
	c.Transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() == releases+"latest" {
			return latestRedirect(stable.Tag), nil
		}
		if req.URL.String() == downloads+stable.Tag+"/"+sums {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(blobs[sums]))}, nil
		}
		if req.URL.String() != tagsAPI+stable.Tag {
			t.Fatal("unexpected download")
		}
		b, _ := json.Marshal(stable)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, nil
	})
	for _, version := range []string{"dev", "v0.1.0", "v0.2.0"} {
		msg, e := installerUpdate(t.Context(), c, version, "windows", "amd64", "desktop", "")
		if e != nil || strings.Contains(msg, "apply") || strings.Contains(msg, "/tag/v0.2.0") != (version != "v0.2.0") {
			t.Fatal(msg, e)
		}
	}
	if _, e := installerUpdate(t.Context(), c, "dev", "other", "arm64", "desktop", ""); e == nil {
		t.Fatal("unsupported desktop")
	}
	for _, system := range []string{"windows", "linux"} {
		for _, arch := range []string{"amd64", "arm64"} {
			msg, e := installerUpdate(t.Context(), c, "dev", system, arch, "desktop", "")
			if e != nil || !strings.Contains(msg, desktopName(stable.Tag, system, arch)) {
				t.Fatal(msg, e)
			}
		}
	}
	stable.Assets = append(stable.Assets, asset{Name: "removed-platform"})
	if _, e := installerUpdate(t.Context(), c, "dev", "linux", "arm64", "desktop", ""); e != nil {
		t.Fatal("unrelated release asset should not block updates", e)
	}
	for _, op := range []string{"apply", "dialog", "recover", "rollback", "check extra"} {
		if Desktop(context.Background(), nil, "v0.2.0", strings.Fields(op), io.Discard, io.Discard) != 50 {
			t.Fatal(op)
		}
	}
}
