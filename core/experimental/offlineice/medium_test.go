//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bytes"
	"encoding/json"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// One fresh owner-private directory per trial. The operator trusts the pin,
// socket reservation and synchronization files separately from the cards.
// All names are constants or local role names, never values from a message.
type medium struct {
	t        *testing.T
	root     *os.Root
	deadline time.Time
}

func openMedium(t *testing.T, dir string) medium {
	t.Helper()
	info, err := os.Lstat(dir)
	if !filepath.IsAbs(dir) || err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		t.Fatal("fresh private directory required")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal("open private directory")
	}
	t.Cleanup(func() { root.Close() })
	return medium{t, root, time.Now().Add(15 * time.Second)}
}

// Atomic publication without replacing an existing round or a partial file.
func (m medium) put(name string, value any) {
	m.t.Helper()
	raw, err := json.Marshal(value)
	if err != nil || len(raw) > 4096 {
		m.t.Fatal("invalid private record")
	}
	tmp := name + ".new"
	f, err := m.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		m.t.Fatal("create private record", name)
	}
	_, err = f.Write(raw)
	if f.Close() != nil || err != nil || m.root.Link(tmp, name) != nil {
		_ = m.root.Remove(tmp)
		m.t.Fatal("publish private record", name)
	}
	if m.root.Remove(tmp) != nil {
		m.t.Fatal("publish private record", name)
	}
}

func (m medium) get(name string, dst any) {
	m.t.Helper()
	for {
		if time.Now().After(m.deadline) || m.t.Context().Err() != nil {
			m.t.Fatal("missing private record", name)
		}
		info, err := m.root.Lstat(name)
		if os.IsNotExist(err) {
			time.Sleep(3 * time.Millisecond)
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 4096 {
			m.t.Fatal("unsafe private record", name)
		}
		break
	}
	f, err := m.root.Open(name)
	if err != nil {
		m.t.Fatal("open private record", name)
	}
	raw, err := io.ReadAll(io.LimitReader(f, 4097))
	if f.Close() != nil || err != nil || len(raw) > 4096 || json.Unmarshal(raw, dst) != nil {
		m.t.Fatal("read private record", name)
	}
	canonical, err := json.Marshal(dst)
	if err != nil || !bytes.Equal(raw, canonical) {
		m.t.Fatal("ambiguous private record", name)
	}
}

func (m medium) take(name string, dst any) {
	m.t.Helper()
	m.get(name, dst)
	if m.root.Remove(name) != nil {
		m.t.Fatal("retire private record", name)
	}
}

func (m medium) wait(name string) {
	m.t.Helper()
	var ready bool
	m.get(name, &ready)
	if !ready {
		m.t.Fatal("peer declined", name)
	}
}

func (m medium) sync(me, other, stage string) {
	m.t.Helper()
	m.put(me+stage, true)
	m.wait(other + stage)
}

var standardCases = []string{"standard", "drift", "dependent", "block", "wrongsource", "wrongtx", "disabled", "expired", "absent", "tampered", "unapproved", "wrongpin", "redirect", "mismatch", "timeout"}

// These four roles can be launched separately, in any order. The matrix
// runner supplies only a fresh directory, role, address family and scenario.
func TestStandardRole(t *testing.T) {
	role := os.Getenv("OCTACT_STUN_ROLE")
	if role == "" {
		t.SkipNow()
	}
	m := openMedium(t, os.Getenv("OCTACT_STUN_DIR"))
	ip := loop
	switch os.Getenv("OCTACT_STUN_FAMILY") {
	case "udp4":
	case "udp6":
		ip = netip.IPv6Loopback()
	default:
		t.Fatal("explicit loopback family required")
	}
	mode := os.Getenv("OCTACT_STUN_CASE")
	if !slices.Contains(standardCases, mode) {
		t.Fatal("explicit standard experiment required")
	}
	switch role {
	case "binding":
		serveBinding(t, m, ip, mode)
	case "gateway":
		runGateway(t, m, ip, mode)
	case "a", "b":
		runPeer(t, m, ip, role, mode)
	default:
		t.Fatal("unknown role")
	}
}
