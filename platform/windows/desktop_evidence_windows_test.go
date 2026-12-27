//go:build octact_ci

package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"octact/core/ports"
)

// Only the isolated packaging driver invokes this test binary, after the
// launcher job drains. Never start a daemon to inspect an unavailable one.
// No key, identity, instance path or book content leaves this process.
func TestClosedDesktopInstance(t *testing.T) {
	dir := os.Getenv("OCTACT_SMOKE_INSTANCE")
	parent := filepath.Dir(dir)
	if !filepath.IsAbs(dir) || dir != filepath.Clean(dir) || filepath.Base(dir) != "instance" ||
		!strings.HasPrefix(filepath.Base(parent), "Oc 中文 #&") ||
		!strings.EqualFold(filepath.Dir(parent), os.Getenv("TMPDIR")) {
		t.Fatal("not a disposable smoke instance")
	}
	h := platform{}
	local := h.IPC(dir)
	me, err := local.CurrentIdentity()
	if err != nil || !me.Verified || verifyPrivate(dir, true, me.AccountID) != nil ||
		verifyPrivate(filepath.Join(dir, "identity"), true, me.AccountID) != nil {
		t.Fatal("instance ownership")
	}
	hash := sha256.Sum256([]byte(me.AccountID + "\x00" + dir))
	id := fmt.Sprintf("%x", hash[:16])
	lock, won, err := local.AcquireLock(id)
	if err != nil || !won {
		t.Fatal("instance owner still present")
	}
	defer lock.Release()
	for _, ep := range []ports.IPCEndpoint{ports.EndpointStop, ports.EndpointAPI, ports.EndpointAdmin} {
		if _, err := os.Stat(address(id, ep)); !os.IsNotExist(err) {
			t.Fatal("IPC endpoint present or indeterminate")
		}
	}
	key, err := h.MasterKey(dir, false)
	if err != nil {
		t.Fatal("test vault unavailable")
	}
	defer clear(key[:])
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte("Octact/v1/instance/" + id))
	derived := mac.Sum(nil)
	defer clear(derived)
	block, err := aes.NewCipher(derived)
	if err != nil {
		t.Fatal("instance cipher")
	}
	box, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		t.Fatal("instance AEAD")
	}
	// Verify the exact initial encoding, including revision zero. Avoid any
	// recovery path that might rewrite evidence during verification.
	for _, name := range []string{"inbound_peers", "outbound_peers"} {
		path := filepath.Join(dir, "identity", name)
		if h.CheckFile(path) != nil {
			t.Fatal("book ownership")
		}
		data, err := os.ReadFile(path)
		if err != nil || len(data) > 1024 {
			t.Fatal("book unreadable")
		}
		raw, err := box.Open(nil, nil, data, []byte(name))
		empty := err == nil && bytes.Equal(raw, []byte(`{"Revision":0,"Peers":{}}`))
		clear(raw)
		if !empty {
			t.Fatal("book not authenticated and empty")
		}
	}
}
