package config

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type testFS struct{ fail bool }

func (*testFS) Secure(dir string) error { return os.MkdirAll(dir, 0700) }
func (*testFS) CheckFile(string) error  { return nil }
func (*testFS) Lock(path string) (io.Closer, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
}
func (f *testFS) Replace(temp, target string) error {
	if f.fail {
		return os.ErrPermission
	}
	return os.Rename(temp, target)
}

func TestWindowsHomeCoexistence(t *testing.T) {
	base := t.TempDir()
	root, local := filepath.Join(base, "Octact"), filepath.Join(base, "Local")
	separate := filepath.Join(local, "Octact-v2")
	legacy := filepath.Join(root, "default")
	check := func(want string) {
		t.Helper()
		if got, err := windowsHome(root, local); err != nil || got != want {
			t.Fatalf("home = %q, %v; want %q", got, err, want)
		}
	}
	write := func(dir, name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("unchanged"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check(root)
	if err := os.MkdirAll(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	check(root)
	write(legacy, "installed")
	check(root)
	write(legacy, "policy.yaml")
	check(separate)
	if _, err := windowsHome(root, "relative"); err == nil {
		t.Fatal("legacy installation without absolute local storage")
	}
	if _, err := os.Lstat(separate); !os.IsNotExist(err) {
		t.Fatal("lookup changed the filesystem")
	}
	for _, name := range []string{"node.lock", "config.json", "hosts.json", "key.pem", "runtime.json", "unknown"} {
		write(root, name)
		check(root)
		if err := os.Remove(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(new(testFS), separate)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	check(separate)
	if err := os.Rename(legacy, filepath.Join(base, "retired")); err != nil {
		t.Fatal(err)
	}
	check(separate)
	write(root, "config.json")
	check(root)
}

func TestStoreLifecycle(t *testing.T) {
	d := t.TempDir()
	t.Setenv("OCTACT_HOME", d)
	if v, err := Home(); err != nil || v != d {
		t.Fatal(v, err)
	}
	fs := new(testFS)
	s, err := Open(fs, d)
	if err != nil {
		t.Fatal(err)
	}
	original := s.Settings()
	if original.ListenAddr != "0.0.0.0:7680" || !original.EasyTierEnabled {
		t.Fatalf("unexpected defaults: %+v", original)
	}
	if !ValidSecret(original.Token) || original.Token == original.MeshSecret || original.NodeID != NodeID(s.Certificate().Certificate[0]) {
		t.Fatal("identity")
	}
	snapshot := s.Settings()
	snapshot.RelayPeers[0] = "bad"
	if s.Settings().RelayPeers[0] == "bad" {
		t.Fatal("snapshot aliases state")
	}
	fs.fail = true
	if s.Update(func(c *Settings) { c.Token = Secret() }) == nil || s.Settings().Token != original.Token {
		t.Fatal("failed write published")
	}
	fs.fail = false
	if err = s.Update(func(c *Settings) { c.Token = Secret(); c.Name = "工作站" }); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			remote := original
			remote.NodeID = NodeID([]byte{byte(i)})
			remote.Name = fmt.Sprintf("host-%d", i)
			h, e := Parse(remote.Code("127.0.0.1:7680"))
			if e != nil || s.Put(h) != nil {
				t.Error("add host", i)
			}
			_ = s.Hosts()
		})
	}
	wg.Wait()
	if len(s.Hosts()) != 6 {
		t.Fatal("lost update")
	}
	h := s.Hosts()[0]
	h.Alias = "changed"
	if s.Put(h) != nil || len(s.Hosts()) != 6 {
		t.Fatal("upsert")
	}
	h.Alias = "local"
	if s.Put(h) == nil {
		t.Fatal("reserved alias")
	}
	if _, err := s.Delete("changed"); err != nil || len(s.Hosts()) != 5 {
		t.Fatal("delete by alias", err)
	}
	current := s.Settings()
	s.Close()
	s, err = Open(fs, d)
	if err != nil {
		t.Fatal(err)
	}
	if c := s.Settings(); c.NodeID != original.NodeID || c.Token == original.Token || c.Token != current.Token || c.Name != "工作站" || len(s.Hosts()) != 5 {
		t.Fatal("reopen")
	}
	s.Close()
	if err = os.Remove(filepath.Join(d, "key.pem")); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(fs, d); err == nil {
		t.Fatal("silently replaced lost key")
	}
}

func TestRejectMalformedCode(t *testing.T) {
	c := Settings{NodeID: NodeID([]byte{1}), Name: "主机", MeshName: "group", MeshSecret: Secret(), Token: Secret()}
	code := c.Code("127.0.0.1:7681")
	for _, bad := range []string{code + "#test", code + "&v=2", code + "&extra=1", strings.Replace(code, "v=2", "v=1", 1), strings.Replace(code, c.Token, "short", 1), strings.Replace(code, "127.0.0.1", "bad%40host", 1)} {
		if _, err := Parse(bad); err == nil {
			t.Fatal("invalid code accepted:", bad)
		}
	}
	// Accept fp alias for id as well.
	fpCode := strings.Replace(code, "id=", "fp=", 1)
	if h, err := Parse(fpCode); err != nil || h.NodeID != c.NodeID {
		t.Fatal("fp alias rejected:", err)
	}
}

func TestWorkspaceMeshIPDeterminism(t *testing.T) {
	idA := NodeID([]byte("node-a"))
	idB := NodeID([]byte("node-b"))
	solo := Settings{NodeID: idA, MeshName: "oct-" + idA[:12]}
	if solo.MeshIP() != "10.79.67.1" {
		t.Fatalf("solo mesh ip = %s", solo.MeshIP())
	}
	sharedA := Settings{NodeID: idA, MeshName: "team-mesh"}
	sharedB := Settings{NodeID: idB, MeshName: "team-mesh"}
	if sharedA.MeshIP() == "10.79.67.1" || sharedB.MeshIP() == "10.79.67.1" {
		t.Fatalf("shared mesh used .1: %s %s", sharedA.MeshIP(), sharedB.MeshIP())
	}
	if sharedA.MeshIP() != DeterministicMeshIP(idA, "") {
		t.Fatal("non-deterministic ip")
	}
	if avoid := DeterministicMeshIP(idA, sharedA.MeshIP()); avoid == sharedA.MeshIP() {
		t.Fatal("avoid IP collision")
	}
}

func TestAddCodeHandlesDuplicateNamesAndRefresh(t *testing.T) {
	s, err := Open(new(testFS), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := s.Settings()
	c.NodeID = NodeID([]byte("first"))
	first, err := s.AddCode(c.Code("127.0.0.1:7680"), "")
	if err != nil {
		t.Fatal(err)
	}
	c.NodeID = NodeID([]byte("second"))
	second, err := s.AddCode(c.Code("127.0.0.1:7681"), "")
	if err != nil || second.Alias == first.Alias {
		t.Fatal("name collision", err)
	}
	c.Token = Secret()
	h, err := s.AddCode(c.Code("127.0.0.1:7681"), "")
	if err != nil || h.Alias != second.Alias || len(s.Hosts()) != 2 || s.Hosts()[1].Token != c.Token {
		t.Fatal("refresh", err)
	}
}

func TestCloseBehavior(t *testing.T) {
	fs := new(testFS)
	dir := t.TempDir()
	s, err := Open(fs, dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Settings().CloseBehavior != "tray" {
		t.Fatal("new default")
	}
	if s.Update(func(c *Settings) { c.CloseBehavior = "other" }) == nil {
		t.Fatal("invalid behavior")
	}
	if err = s.Update(func(c *Settings) { c.CloseBehavior = "exit" }); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(fs, dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Settings().CloseBehavior != "exit" {
		t.Fatal("not saved")
	}
	s.Close()
	path := filepath.Join(dir, "config.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err = json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	delete(raw, "close_behavior")
	for _, legacy := range []bool{true, false} {
		if !legacy {
			raw["close_behavior"] = ""
		}
		b, _ = json.Marshal(raw)
		if err = os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		s, err = Open(fs, dir)
		if err != nil {
			t.Fatal(err)
		}
		if s.Settings().CloseBehavior != "tray" {
			t.Fatal("legacy default")
		}
		s.Close()
	}
}
