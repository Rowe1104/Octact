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

type dialogHost struct {
	Host
	locale   string
	messages []string
}

func (h *dialogHost) Target() (string, string) { return "windows", "amd64" }
func (h *dialogHost) SystemLocale() string     { return h.locale }
func (h *dialogHost) UpdateDialog(msg string, confirm bool) bool {
	h.messages = append(h.messages, msg)
	return confirm
}

func TestEnglishUpdateCheckDialog(t *testing.T) {
	stable, _ := fixture("v0.2.0", []byte("data"))
	stable.Body = "Release notes"
	client := github()
	client.Transport = transport(func(*http.Request) (*http.Response, error) {
		b, _ := json.Marshal(stable)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, nil
	})
	h := &dialogHost{locale: "en-US"}
	c := command{
		Host: h, client: client, system: "windows", current: "v0.1.0", englishDialog: true,
		show: func(text string) { h.UpdateDialog(text, false) },
	}
	if err := c.execute(t.Context(), "check", ""); err != nil {
		t.Fatal(err)
	}
	const want = "Current version v0.1.0 · GitHub release v0.2.0\nRelease notes\nRun octact-cli.exe update apply to install."
	if len(h.messages) != 1 || h.messages[0] != want {
		t.Fatalf("unexpected check dialog: %q", h.messages)
	}
}

func TestUpdateDialogLocale(t *testing.T) {
	for locale, want := range map[string][]string{
		"zh-CN": {"连接 GitHub", "开发构建", "发布来源"},
		"en-US": {"Check GitHub", "Development builds", "release source"},
	} {
		h := &dialogHost{locale: locale}
		stable, _ := fixture("v0.2.0", []byte("data"))
		client := github()
		client.Transport = transport(func(req *http.Request) (*http.Response, error) {
			b, _ := json.Marshal(stable)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, nil
		})
		l := Installation{Host: h, Image: t.TempDir(), Version: "dev"}
		if code := l.Run(t.Context(), client, []string{"dialog"}, io.Discard, io.Discard); code != 50 || len(h.messages) != 3 {
			t.Fatal(code, h.messages)
		}
		for i, part := range want {
			if !strings.Contains(h.messages[i], part) {
				t.Fatal(h.messages)
			}
		}
	}
}
