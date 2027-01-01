// Package config owns the v2 node's private, single-writer state.
package config

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"octact/core/ports"
)

type Files interface {
	ports.StateFS
	Secure(string) error
	CheckFile(string) error
}

type Settings struct {
	NodeID          string   `json:"node_id"`
	Name            string   `json:"name"`
	ListenAddr      string   `json:"listen_addr"`
	Token           string   `json:"token"`
	EasyTierEnabled bool     `json:"easytier_enabled"`
	MeshName        string   `json:"mesh_name"`
	MeshSecret      string   `json:"mesh_secret"`
	RelayPeers      []string `json:"relay_peers"`
	CloseBehavior   string   `json:"close_behavior"`
	Theme           string   `json:"theme"`
}

type Host struct {
	// Registration is unique within this open store, including remove/re-add.
	Registration uint64    `json:"-"`
	Alias        string    `json:"alias"`
	NodeID       string    `json:"node_id"`
	LANAddr      string    `json:"lan_addr"`
	MeshName     string    `json:"mesh_name,omitempty"`
	MeshSecret   string    `json:"mesh_secret,omitempty"`
	MeshIP       string    `json:"mesh_ip,omitempty"`
	Token        string    `json:"token"`
	AddedAt      time.Time `json:"added_at"`
}

type Store struct {
	pairings      pairingSlot
	registrations uint64
	fresh         bool
	mu            sync.RWMutex
	dir           string
	fs            Files
	lock          io.Closer
	settings      Settings
	hosts         []Host
	certificate   tls.Certificate
}

var ErrInvalid = errors.New("ERR_INVALID_CONFIG")

var DefaultRelayPeers = []string{
	"tcp://225284.xyz:11010",
	"tcp://dreamlife.indevs.in:11010",
}

func DefaultHome() (string, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		return windowsHome(filepath.Join(d, "Octact"), os.Getenv("LOCALAPPDATA"))
	}
	return filepath.Join(d, "octact"), nil
}

// v1 kept its private instance in Octact/default. Its parent can be shared
// and must never be made private in place. A v2 root takes precedence, even
// if incomplete or inaccessible. Never retry a failed Secure in another dir.
func windowsHome(root, local string) (string, error) {
	info, err := os.Lstat(root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	legacy := false
	if err == nil {
		if !info.IsDir() {
			return "", ErrInvalid
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return "", err
		}
		if len(entries) > 0 {
			if len(entries) != 1 || !entries[0].IsDir() || !strings.EqualFold(entries[0].Name(), "default") {
				return root, nil
			}
			legacy, err = hasFiles(filepath.Join(root, "default"), "installed", "policy.yaml")
			if err != nil {
				return "", err
			}
		}
	}
	if !filepath.IsAbs(local) {
		if legacy {
			return "", ErrInvalid
		}
		return root, nil
	}
	separate := filepath.Join(local, "Octact-v2")
	// Keep the same identity if the old installation is later removed.
	if info, err := os.Lstat(separate); err == nil {
		if !info.IsDir() {
			return "", ErrInvalid
		}
		existing, err := hasFiles(separate, "config.json", "key.pem", "cert.pem")
		if err != nil {
			return "", err
		}
		if existing {
			return separate, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if legacy {
		return separate, nil
	}
	return root, nil
}

func hasFiles(dir string, names ...string) (bool, error) {
	for _, name := range names {
		info, err := os.Lstat(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !info.Mode().IsRegular() {
			return false, ErrInvalid
		}
	}
	return true, nil
}

func Home() (string, error) {
	if d := os.Getenv("OCTACT_HOME"); d != "" {
		if !filepath.IsAbs(d) {
			return "", ErrInvalid
		}
		return filepath.Clean(d), nil
	}
	return DefaultHome()
}

func Secret() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func ValidSecret(s string) bool {
	b, e := base64.RawURLEncoding.Strict().DecodeString(s)
	return len(s) == 43 && e == nil && len(b) == 32
}

func ValidFingerprint(s string) bool {
	id, e := hex.DecodeString(s)
	return e == nil && len(id) == 32 && hex.EncodeToString(id) == s
}

func Label(s string) bool {
	return s != "" && len(s) <= 128 && strings.TrimSpace(s) == s && utf8.ValidString(s) && !strings.ContainsRune(s, utf8.RuneError) && strings.IndexFunc(s, unicode.IsControl) < 0 && !strings.ContainsAny(s, "/?#&=")
}

func ValidAddress(addr string, listen bool) bool {
	host, p, e := net.SplitHostPort(addr)
	port, err := strconv.ParseUint(p, 10, 16)
	if e != nil || err != nil || host == "" {
		return false
	}
	if listen {
		_, e := netip.ParseAddr(host)
		return e == nil
	}
	return port > 0 && !strings.ContainsAny(host, " /?#@\t\n\r") && len(host) <= 253
}

func ValidRelayPeer(peer string) bool {
	u, e := url.Parse(peer)
	if e != nil || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || !ValidAddress(u.Host, false) {
		return false
	}
	return slices.Contains([]string{"tcp", "udp", "wss", "wg"}, u.Scheme)
}

func (c Settings) valid() bool {
	if c.CloseBehavior != "" && c.CloseBehavior != "tray" && c.CloseBehavior != "exit" {
		return false
	}
	if !Label(c.Name) || !ValidAddress(c.ListenAddr, true) || !ValidSecret(c.Token) || !Label(c.MeshName) || !Label(c.MeshSecret) || !slices.Contains([]string{"light", "dark", "system"}, c.Theme) || len(c.RelayPeers) > 32 {
		return false
	}
	for _, peer := range c.RelayPeers {
		if !ValidRelayPeer(peer) {
			return false
		}
	}
	return true
}

func (s *Store) read(name string) ([]byte, error) {
	path := filepath.Join(s.dir, name)
	info, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() || info.Size() > 4<<20 || s.fs.CheckFile(path) != nil {
		return nil, ErrInvalid
	}
	return os.ReadFile(path)
}

func (s *Store) save(name string, v any) error {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil || len(b) >= 4<<20 {
		return ErrInvalid
	}
	return ports.SaveState(s.fs, filepath.Join(s.dir, name), append(b, '\n'))
}

func (s *Store) loadKey(fresh bool) error {
	key, err := s.read("key.pem")
	if errors.Is(err, os.ErrNotExist) && fresh {
		_, priv, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return e
		}
		der, e := x509.MarshalPKCS8PrivateKey(priv)
		if e != nil {
			return e
		}
		key = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
		err = ports.SaveState(s.fs, filepath.Join(s.dir, "key.pem"), key)
	}
	if err != nil {
		return err
	}
	block, _ := pem.Decode(key)
	if block == nil {
		return ErrInvalid
	}
	parsed, e := x509.ParsePKCS8PrivateKey(block.Bytes)
	priv, ok := parsed.(ed25519.PrivateKey)
	if e != nil || !ok {
		return ErrInvalid
	}
	cert, err := s.read("cert.pem")
	if errors.Is(err, os.ErrNotExist) && fresh {
		now := time.Now()
		serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		if e != nil {
			return e
		}
		tmpl := &x509.Certificate{
			SerialNumber: serial,
			NotBefore:    now.Add(-time.Hour),
			NotAfter:     now.AddDate(10, 0, 0),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			DNSNames:     []string{"octact.local"},
		}
		der, e := x509.CreateCertificate(rand.Reader, tmpl, tmpl, priv.Public(), priv)
		if e != nil {
			return e
		}
		cert = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
		err = ports.SaveState(s.fs, filepath.Join(s.dir, "cert.pem"), cert)
	}
	if err != nil {
		return err
	}
	s.certificate, err = tls.X509KeyPair(cert, key)
	return err
}

// NodeID pins the leaf certificate SHA-256 fingerprint before a client discloses its access token.
func NodeID(der []byte) string {
	digest := sha256.Sum256(der)
	return hex.EncodeToString(digest[:])
}

// MatchesPeer verifies a pinned, self-signed v2 leaf instead of a public CA chain.
func MatchesPeer(cs tls.ConnectionState, pin string) bool {
	if len(cs.PeerCertificates) != 1 {
		return false
	}
	leaf := cs.PeerCertificates[0]
	now := time.Now()
	return NodeID(leaf.Raw) == pin && !now.Before(leaf.NotBefore) && !now.After(leaf.NotAfter) &&
		leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) == nil
}

// AcceptsBearer checks the current node access key, including after rotation.
func (s *Store) AcceptsBearer(header string) bool {
	return subtle.ConstantTimeCompare([]byte(header), []byte("Bearer "+s.Settings().Token)) == 1
}

func Open(fs Files, dir string) (*Store, error) {
	if !filepath.IsAbs(dir) {
		return nil, ErrInvalid
	}
	if err := fs.Secure(dir); err != nil {
		return nil, err
	}
	lock, e := fs.Lock(filepath.Join(dir, "node.lock"))
	if e != nil {
		return nil, e
	}
	s := &Store{fs: fs, dir: dir, lock: lock, hosts: []Host{}}
	ok := false
	defer func() {
		if !ok {
			lock.Close()
		}
	}()
	b, e := s.read("config.json")
	fresh := errors.Is(e, os.ErrNotExist)
	s.fresh = fresh
	if !fresh && (e != nil || !utf8.Valid(b) || json.Unmarshal(b, &s.settings) != nil || !s.settings.valid()) {
		return nil, ErrInvalid
	}
	if s.settings.CloseBehavior == "" {
		s.settings.CloseBehavior = "tray"
	}
	if e = s.loadKey(fresh); e != nil {
		return nil, e
	}
	id := NodeID(s.certificate.Certificate[0])
	if fresh {
		name, e := os.Hostname()
		if e != nil || !Label(name) {
			name = "oct-" + id[:12]
		}
		s.settings = Settings{
			NodeID:          id,
			Name:            name,
			ListenAddr:      "0.0.0.0:7680",
			Token:           Secret(),
			EasyTierEnabled: true,
			MeshName:        "oct-" + id[:12],
			MeshSecret:      Secret(),
			RelayPeers:      slices.Clone(DefaultRelayPeers),
			Theme:           "system",
			CloseBehavior:   "tray",
		}
		if _, limited := fs.(ports.LANOnly); limited {
			s.settings.ListenAddr = "127.0.0.1:0"
			s.settings.EasyTierEnabled = false
			s.settings.RelayPeers = nil
		}
		if e = s.save("config.json", s.settings); e != nil {
			return nil, e
		}
	}
	if s.settings.NodeID != id {
		return nil, ErrInvalid
	}
	b, e = s.read("hosts.json")
	if errors.Is(e, os.ErrNotExist) {
		if e = s.save("hosts.json", s.hosts); e != nil {
			return nil, e
		}
	} else if e != nil || !utf8.Valid(b) || json.Unmarshal(b, &s.hosts) != nil || s.hosts == nil || !s.validHosts(s.hosts) {
		return nil, ErrInvalid
	}
	ok = true
	return s, nil
}

func (s *Store) Close() error {
	s.pairings.close(s)
	return s.lock.Close()
}

func (s *Store) Certificate() tls.Certificate { return s.certificate }

// Fresh reports whether this instance created its configuration under the node lock.
func (s *Store) Fresh() bool { return s.fresh }

func (s *Store) Settings() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.settings
	c.RelayPeers = slices.Clone(c.RelayPeers)
	return c
}

func (s *Store) Update(fn func(*Settings)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.settings
	c.RelayPeers = slices.Clone(c.RelayPeers)
	fn(&c)
	if c.CloseBehavior == "" {
		c.CloseBehavior = "tray"
	}
	if c.NodeID != s.settings.NodeID || !c.valid() {
		return ErrInvalid
	}
	if e := s.save("config.json", c); e != nil {
		return e
	}
	c.RelayPeers = slices.Clone(c.RelayPeers)
	s.settings = c
	return nil
}

func (s *Store) Hosts() []Host {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.hosts)
}

func (s *Store) Find(query string) (Host, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, h := range s.hosts {
		if h.NodeID == query || strings.EqualFold(h.Alias, query) {
			return h, true
		}
	}
	return Host{}, false
}

func (s *Store) validHosts(hosts []Host) bool {
	seen := map[string]bool{"local": true, s.settings.NodeID: true}
	for _, h := range hosts {
		alias := strings.ToLower(h.Alias)
		if !h.valid() || seen[alias] || seen[h.NodeID] || h.AddedAt.IsZero() {
			return false
		}
		seen[alias] = true
		seen[h.NodeID] = true
	}
	return true
}

// AddCode resolves duplicate device names atomically. Refreshing a saved
// device with a new token preserves the local alias.
func (s *Store) AddCode(code, alias string) (Host, error) {
	h, err := Parse(code)
	if err != nil {
		return Host{}, err
	}
	return s.addResolved(h, alias)
}

// AddManual registers or updates a host from explicit address, token, and pinned fingerprint.
func (s *Store) AddManual(h Host, alias string) (Host, error) {
	if alias != "" {
		h.Alias = alias
	}
	return s.addResolved(h, alias)
}

func (s *Store) addResolved(h Host, alias string) (Host, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if alias != "" {
		h.Alias = alias
	} else {
		clash := strings.EqualFold(h.Alias, "local")
		for _, old := range s.hosts {
			if old.NodeID == h.NodeID {
				h.Alias = old.Alias
				clash = false
				break
			}
			if strings.EqualFold(old.Alias, h.Alias) {
				clash = true
			}
		}
		if clash {
			if len(h.Alias) > 115 {
				h.Alias = "oct"
			}
			h.Alias += "-" + h.NodeID[:12]
		}
	}
	if err := s.put(h); err != nil {
		return Host{}, err
	}
	return h, nil
}

// UpdateHost changes an existing record under the same lock as Delete.
// Never accept credentials for a different certificate or revive a removed host.
func (s *Store) UpdateHost(id, alias, code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if (alias == "") == (code == "") {
		return ErrInvalid
	}
	for _, h := range s.hosts {
		if h.NodeID != id {
			continue
		}
		if code != "" {
			next, err := Parse(code)
			if err != nil || next.NodeID != id {
				return ErrInvalid
			}
			next.Alias = h.Alias
			h = next
		} else {
			h.Alias = alias
		}
		return s.put(h)
	}
	return ErrInvalid
}

func (s *Store) Put(h Host) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.put(h)
}

func (s *Store) put(h Host) error {
	next := slices.Clone(s.hosts)
	idx := slices.IndexFunc(next, func(old Host) bool { return old.NodeID == h.NodeID })
	if idx == -1 {
		s.registrations++
		h.Registration = s.registrations
		h.AddedAt = time.Now().UTC()
		next = append(next, h)
	} else {
		h.Registration = next[idx].Registration
		h.AddedAt = next[idx].AddedAt
		next[idx] = h
	}
	if !s.validHosts(next) {
		return ErrInvalid
	}
	if e := s.save("hosts.json", next); e != nil {
		return e
	}
	s.hosts = next
	return nil
}

// Delete removes a host by node_id or case-insensitive alias.
func (s *Store) Delete(idOrAlias string) (Host, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := slices.IndexFunc(s.hosts, func(h Host) bool {
		return h.NodeID == idOrAlias || strings.EqualFold(h.Alias, idOrAlias)
	})
	if idx == -1 {
		return Host{}, os.ErrNotExist
	}
	removed := s.hosts[idx]
	next := slices.Delete(slices.Clone(s.hosts), idx, idx+1)
	if e := s.save("hosts.json", next); e != nil {
		return Host{}, e
	}
	s.hosts = next
	return removed, nil
}

func (h Host) valid() bool {
	if !ValidFingerprint(h.NodeID) || !Label(h.Alias) || !ValidAddress(h.LANAddr, false) || !ValidSecret(h.Token) {
		return false
	}
	hasMesh := h.MeshName != "" || h.MeshSecret != "" || h.MeshIP != ""
	if !hasMesh {
		return true
	}
	ip, err := netip.ParseAddr(h.MeshIP)
	return Label(h.MeshName) && Label(h.MeshSecret) && err == nil && ip.Is4() && ip.IsPrivate()
}

func (c Settings) Code(addr string) string {
	return c.code(addr, true)
}

func (c Settings) LANCode(addr string) string {
	return c.code(addr, false)
}

func (c Settings) code(addr string, mesh bool) string {
	q := url.Values{
		"v":    {"2"},
		"id":   {c.NodeID},
		"name": {c.Name},
		"lan":  {addr},
		"tok":  {c.Token},
	}
	if mesh {
		q.Set("mesh", c.MeshName)
		q.Set("mkey", c.MeshSecret)
		q.Set("mip", c.MeshIP())
	}
	return "octact://connect?" + q.Encode()
}

// MeshIP derives a deterministic private IPv4 in 10.79.67.x for this node.
// Solo per-node meshes use 10.79.67.1; shared workspace meshes deterministically
// hash the node ID into 10.79.67.2..254 so multiple hosts coexist without collision.
func (c Settings) MeshIP() string {
	if len(c.NodeID) >= 12 && c.MeshName == "oct-"+c.NodeID[:12] {
		return "10.79.67.1"
	}
	return DeterministicMeshIP(c.NodeID, "")
}

// DeterministicMeshIP computes a stable 10.79.67.2..254 address from nodeID,
// avoiding avoidIP if non-empty.
func DeterministicMeshIP(nodeID, avoidIP string) string {
	digest := sha256.Sum256([]byte(nodeID))
	octet := 2 + int(binary.BigEndian.Uint16(digest[:2])%253)
	candidate := "10.79.67." + strconv.Itoa(octet)
	if candidate == avoidIP {
		octet = 2 + (octet-1)%253
		candidate = "10.79.67." + strconv.Itoa(octet)
	}
	return candidate
}

func Parse(code string) (Host, error) {
	if len(code) > 4096 || !strings.HasPrefix(code, "octact://connect?") || strings.Contains(code, "#") {
		return Host{}, ErrInvalid
	}
	q, e := url.ParseQuery(strings.TrimPrefix(code, "octact://connect?"))
	if e != nil || q.Get("v") != "2" {
		return Host{}, ErrInvalid
	}
	for k, v := range q {
		if len(v) != 1 {
			return Host{}, ErrInvalid
		}
		switch k {
		case "v", "id", "fp", "name", "lan", "mesh", "mkey", "mip", "tok":
		default:
			return Host{}, ErrInvalid
		}
	}
	id := q.Get("id")
	if fp := q.Get("fp"); fp != "" {
		if id != "" && id != fp {
			return Host{}, ErrInvalid
		}
		id = fp
	}
	h := Host{
		Alias:      q.Get("name"),
		NodeID:     id,
		LANAddr:    q.Get("lan"),
		MeshName:   q.Get("mesh"),
		MeshSecret: q.Get("mkey"),
		MeshIP:     q.Get("mip"),
		Token:      q.Get("tok"),
	}
	if !h.valid() {
		return Host{}, ErrInvalid
	}
	return h, nil
}
