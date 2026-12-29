//go:build linux

package uds

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestGUIHelloAndPins(t *testing.T) {
	hello := map[string]any{"role": "gui", "v": float64(1), "nonce": "nonce", "instance": "instance", "op": "hello", "generation": float64(3)}
	if !validGUIHello(hello, "nonce", "instance", 3) {
		t.Fatal("valid hello refused")
	}
	for key, old := range hello {
		hello[key] = "wrong"
		if validGUIHello(hello, "nonce", "instance", 3) {
			t.Fatal("accepted invalid", key)
		}
		hello[key] = old
	}
	hello["extra"] = true
	if validGUIHello(hello, "nonce", "instance", 3) {
		t.Fatal("additional fields allowed")
	}
	if GUI(t.Context(), GUIHashes{}, "wayland") != nil {
		t.Fatal("unbound CLI enabled desktop helper")
	}
}

func TestGUIFileTrust(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "sandbox")
	if err := os.WriteFile(f, []byte("abc"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	if verifiedFile(f, fmt.Sprintf("%x", sha256.Sum256([]byte("abc"))), 0644) {
		t.Fatal("writable ancestor")
	}
	const path = "/usr/bin/env"
	data, err := os.ReadFile(path)
	if err != nil || !trusted(path) {
		t.Skip("no trusted /usr/bin/env fixture")
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	if !verifiedFile(path, digest, info.Mode()) || verifiedFile(path, digest, 0600) || verifiedFile(path, "wrong", info.Mode()) {
		t.Fatal("mode or digest binding")
	}
}
