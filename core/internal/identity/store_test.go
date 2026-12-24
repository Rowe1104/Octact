package identity

import (
	"bytes"
	"crypto/rand"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type vault [32]byte

func (v vault) Unlock(string, bool) ([32]byte, error) { return v, nil }

func TestVaultAndLeaf(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	if _, err := Open(dir, nil, true, now); err == nil {
		t.Fatal("no vault")
	}
	var key vault
	rand.Read(key[:])
	s, err := Open(dir, key, true, now)
	if err != nil {
		t.Fatal(err)
	}
	fp := s.Fingerprint()
	leaf := s.Certificate().Leaf
	for _, change := range []func(*x509.Certificate){
		func(c *x509.Certificate) { c.IsCA = true },
		func(c *x509.Certificate) { c.ExtKeyUsage = c.ExtKeyUsage[:1] },
		func(c *x509.Certificate) { c.ExtKeyUsage = c.ExtKeyUsage[1:] },
		func(c *x509.Certificate) { c.NotAfter = now },
		func(c *x509.Certificate) { c.NotBefore = now.Add(time.Hour) },
		func(c *x509.Certificate) { c.KeyUsage = 0 },
		func(c *x509.Certificate) { c.PublicKeyAlgorithm = x509.RSA },
		func(c *x509.Certificate) { c.Signature = nil },
	} {
		c := *leaf
		change(&c)
		if _, err := VerifyLeaf([]*x509.Certificate{&c}, now); err == nil {
			t.Fatal("invalid certificate accepted")
		}
	}
	if _, err := VerifyLeaf([]*x509.Certificate{leaf, leaf}, now); err == nil {
		t.Fatal("extra certificate")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "identity"))
	if err != nil || bytes.Contains(data, leaf.Raw) {
		t.Fatal("credential storage")
	}
	if _, err := Open(dir, key, true, now); err == nil {
		t.Fatal("overwritten")
	}
	other := key
	other[0] ^= 1
	if _, err := Open(dir, other, false, now); err == nil {
		t.Fatal("wrong key")
	}
	s, err = Open(dir, key, false, now)
	if err != nil || s.Fingerprint() != fp {
		t.Fatal("identity restart")
	}
	defer s.Close()
	data, err = os.ReadFile(filepath.Join(dir, inbound))
	if err != nil || os.WriteFile(filepath.Join(dir, outbound), data, 0600) != nil {
		t.Fatal("fixture")
	}
	if _, err = s.Load(false); err == nil {
		t.Fatal("swapped books")
	}
}
