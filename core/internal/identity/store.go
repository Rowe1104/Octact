// Package identity owns a single installation. The platform holds the exclusive
// instance lock and verifies the private directory ACL before unlocking it.
package identity

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"time"
)

var ErrLocked = errors.New("identity locked")

// Vault must authenticate the local installation, verify ownership, exclude
// links and other writers and supply a unique OS-protected key per instance.
// There is deliberately no default implementation or disk key fallback.
type Vault interface {
	Unlock(dir string, create bool) ([32]byte, error)
}

type Store struct {
	root *os.Root
	box  cipher.AEAD
	cert tls.Certificate
	fp   string
}

type material struct{ Seed, DER []byte }

func issue(now time.Time) (material, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return material{}, err
	}
	c := &x509.Certificate{Subject: pkix.Name{CommonName: "Octact"}, NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(1, 0, 0),
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, c, c, pub, key)
	return material{key.Seed(), der}, err
}

// VerifyLeaf is the entire replacement for public CA and DNS verification.
// TLS additionally requires proof of key possession from both endpoints.
func VerifyLeaf(chain []*x509.Certificate, now time.Time) (string, error) {
	if len(chain) != 1 || chain[0] == nil {
		return "", ErrLocked
	}
	c := chain[0]
	if c.IsCA || len(c.UnhandledCriticalExtensions) != 0 || c.PublicKeyAlgorithm != x509.Ed25519 ||
		c.SignatureAlgorithm != x509.PureEd25519 || !bytes.Equal(c.RawIssuer, c.RawSubject) ||
		c.KeyUsage&x509.KeyUsageDigitalSignature == 0 ||
		!slices.Contains(c.ExtKeyUsage, x509.ExtKeyUsageServerAuth) || !slices.Contains(c.ExtKeyUsage, x509.ExtKeyUsageClientAuth) ||
		now.Before(c.NotBefore) || !now.Before(c.NotAfter) || c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature) != nil {
		return "", ErrLocked
	}
	hash := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return base64.RawURLEncoding.EncodeToString(hash[:]), nil
}

type Peer struct {
	LAN               bool `json:",omitempty"`
	Overlay           bool `json:",omitempty"`
	FP, Name          string
	Endpoints, Scopes []string
	Generation        uint64
}
type Book struct {
	Revision uint64
	Peers    map[string]Peer
}

const (
	inbound  = "inbound_peers"
	outbound = "outbound_peers"
)

func Open(dir string, v Vault, create bool, now time.Time) (*Store, error) {
	if v == nil {
		return nil, ErrLocked
	}
	key, err := v.Unlock(dir, create)
	if err != nil || key == [32]byte{} {
		return nil, ErrLocked
	}
	defer clear(key[:])
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, ErrLocked
	}
	box, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, ErrLocked
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, ErrLocked
	}
	s := &Store{root: root, box: box}
	ok := false
	defer func() {
		if !ok {
			root.Close()
		}
	}()
	if create {
		files, err := root.Open(".")
		if err != nil {
			return nil, ErrLocked
		}
		_, err = files.ReadDir(1)
		if files.Close() != nil || err != io.EOF {
			return nil, ErrLocked
		}
		m, err := issue(now)
		if err != nil {
			return nil, ErrLocked
		}
		defer clear(m.Seed)
		empty := Book{Peers: map[string]Peer{}}
		if s.write("identity", m) != nil || s.Save(true, empty) != nil || s.Save(false, empty) != nil {
			return nil, ErrLocked
		}
	}
	var m material
	if s.read("identity", &m) != nil || len(m.Seed) != ed25519.SeedSize {
		return nil, ErrLocked
	}
	defer clear(m.Seed)
	leaf, err := x509.ParseCertificate(m.DER)
	if err != nil {
		return nil, ErrLocked
	}
	sk := ed25519.NewKeyFromSeed(m.Seed)
	s.fp, err = VerifyLeaf([]*x509.Certificate{leaf}, now)
	if err != nil || !sk.Public().(ed25519.PublicKey).Equal(leaf.PublicKey) {
		return nil, ErrLocked
	}
	s.cert = tls.Certificate{Certificate: [][]byte{m.DER}, PrivateKey: sk, Leaf: leaf}
	ok = true
	return s, nil
}

func (s *Store) Close() error                 { return s.root.Close() }
func (s *Store) Fingerprint() string          { return s.fp }
func (s *Store) Certificate() tls.Certificate { return s.cert }

func (s *Store) read(name string, v any) error {
	f, err := s.root.Open(name)
	if err != nil {
		return ErrLocked
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil || len(data) >= 1<<20 {
		return ErrLocked
	}
	raw, err := s.box.Open(nil, nil, data, []byte(name))
	if err != nil {
		return ErrLocked
	}
	defer clear(raw)
	if json.Unmarshal(raw, v) != nil {
		return ErrLocked
	}
	return nil
}

func (s *Store) write(name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return ErrLocked
	}
	defer clear(raw)
	data := s.box.Seal(nil, nil, raw, []byte(name))
	tmp := name + "." + rand.Text()
	f, err := s.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return ErrLocked
	}
	defer s.root.Remove(tmp)
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil || s.root.Rename(tmp, name) != nil {
		return ErrLocked
	}
	return nil
}

func bookName(in bool) string {
	if in {
		return inbound
	}
	return outbound
}

// Prepare records the fail-closed book before a replacement. Only the
// instance's serialized book writer calls Prepare/Save/Finish. On an
// interrupted grant keep the previous book, on removal keep the new one.
func (s *Store) Prepare(in bool, safe Book) error {
	if safe.Peers == nil || len(safe.Peers) > 64 {
		return ErrLocked
	}
	return s.write(bookName(in)+".recovery", safe)
}

func (s *Store) Finish(in bool) error {
	if s.root.Remove(bookName(in)+".recovery") != nil {
		return ErrLocked
	}
	return nil
}

// Load is for exclusive startup, never concurrent with a change. Recovering
// twice after interruption is safe: the same authenticated book is installed.
func (s *Store) Load(in bool) (Book, error) {
	var b Book
	name := bookName(in) + ".recovery"
	if _, err := s.root.Lstat(name); err == nil {
		if s.read(name, &b) != nil || s.Save(in, b) != nil || s.Finish(in) != nil {
			return Book{}, ErrLocked
		}
		return b, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Book{}, ErrLocked
	}
	if s.read(bookName(in), &b) != nil || b.Peers == nil || len(b.Peers) > 64 {
		return Book{}, ErrLocked
	}
	return b, nil
}
func (s *Store) Save(in bool, b Book) error {
	if b.Peers == nil || len(b.Peers) > 64 {
		return ErrLocked
	}
	return s.write(bookName(in), b)
}
