package main

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"testing"
)

func TestWindowsSystemProxySelection(t *testing.T) {
	u, _ := url.Parse("https://api.github.com/releases")
	for _, tc := range []struct{ proxies, bypass, want string }{
		{"127.0.0.1:7890", "", "http://127.0.0.1:7890"},
		{"http=localhost:1;https=localhost:2", "", "http://localhost:2"},
		{"https=https://proxy.example:8443;http=other", "", "https://proxy.example:8443"},
		{"http=localhost:1", "", ""},
		{"127.0.0.1:7890", "<local>;*.GITHUB.com", ""},
		{"127.0.0.1:7890", "https://api.github.com:443", ""},
		{"127.0.0.1:7890", "http://api.github.com:80;github.com", "http://127.0.0.1:7890"},
		{"", "", ""},
	} {
		proxy, err := selectProxy(u, tc.proxies, tc.bypass)
		got := ""
		if proxy != nil {
			got = proxy.String()
		}
		if err != nil || got != tc.want {
			t.Fatal(tc, got, err)
		}
	}
	if _, err := selectProxy(u, "file:///local", ""); err == nil {
		t.Fatal("unsupported proxy")
	}
}

func TestWindowsSetupHandoff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Octact-desktop-v1.2.3-windows-"+runtime.GOARCH+"-Setup.exe")
	if !setupName.MatchString(filepath.Base(path)) || setupName.MatchString("Octact.exe") {
		t.Fatal("setup name")
	}
	if !slices.Equal(setupArgs(path), []string{path, "/SILENT", "/SP-", "/SUPPRESSMSGBOXES", "/NORESTART", "/NOCLOSEAPPLICATIONS", "/OCTACT_RELAUNCH=1", "/OCTACT_INSTANCE=" + filepath.Dir(filepath.Dir(path)), "/OCTACT_PARENT=" + strconv.Itoa(os.Getpid())}) {
		t.Fatal("wrong launch arguments")
	}
	if err := os.WriteFile(path, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := (platform{}).LaunchWindowsInstaller(path, "wrong"); err != os.ErrInvalid {
		t.Fatal("accepted changed file", err)
	}
}
