package pathguard

import (
	"os"
	"testing"

	"octact/core/ports"
)

type node struct {
	id       ports.Identity
	children map[string]*node
}

func dir(id uint64) *node {
	return &node{ports.Identity{Volume: 1, File: id, Directory: true}, make(map[string]*node)}
}
func (n *node) Volume(v string) (ports.Handle, error) {
	if v != "/" {
		return nil, os.ErrInvalid
	}
	return n, nil
}
func (n *node) Close() error       { return nil }
func (n *node) ID() ports.Identity { return n.id }
func (n *node) Names() ([]string, error) {
	var names []string
	for k := range n.children {
		names = append(names, k)
	}
	return names, nil
}
func (n *node) Child(s string) (ports.Handle, error) {
	if h := n.children[s]; h != nil {
		return h, nil
	}
	return nil, os.ErrNotExist
}

// Model a volume where opening an 8.3 name succeeds but enumeration
// reports only the long name, even on hosts without short-name creation.
type shortAliasDir struct{ *node }

func (d shortAliasDir) Child(name string) (ports.Handle, error) {
	if name == "LONGNA~1" {
		name = "Long name"
	}
	return d.node.Child(name)
}

func TestUnlistedShortAlias(t *testing.T) {
	d := shortAliasDir{dir(1)}
	d.children["Long name"] = dir(2)
	g := &Guard{}
	h, err := g.child(d, "Long name", false)
	if err != nil {
		t.Fatal(err)
	}
	h.Close()
	for _, private := range []bool{false, true} {
		if _, err := g.child(d, "LONGNA~1", private); err != Denied {
			t.Fatal("unlisted alias accepted", private, err)
		}
	}
	if _, err := g.lookup(d, "LONGNA~1", false, true, false); err != Denied {
		t.Fatal("existing alias considered absent", err)
	}
}

func tree() (*node, Config) {
	volume := dir(1)
	data := dir(2)
	volume.children["data"] = data
	data.children["private"] = dir(3)
	data.children["中文 😀"] = dir(4)
	data.children["中文 😀"].children["café.txt"] = &node{id: ports.Identity{Volume: 1, File: 5}}
	volume.children["else"] = dir(6)
	volume.children["else"].children["doc"] = dir(7)
	const p = "/data/private"
	return volume, Config{Read: []string{"/data", "/else"}, Write: []string{"/data"}, Globs: []string{"tmp/**/s*.key", "中文 😀/abc/*", "x[0]"}, Private: Private{p, p, p, p, p, p, p, p, p}}
}

func TestRules(t *testing.T) {
	v, c := tree()
	g, err := New(v, c)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	for _, name := range []string{"", "a/", "/a", "a//b", "a/./b", "..", "a/..", "a\\b", "X:/a", "a\x00b", "x\n", "a\u0080", "a\ufffd", "a:b", "a.", "a ", "con.txt", "aux", "PRN ", "nul.abc", "COM1", "lpt9.ext", "com¹", "foo\"bar", "*.db", "\\\\?\\X:\\tmp", "\\\\.\\C:"} {
		if _, err := g.Pin("/data", name, Read); err != Denied {
			t.Errorf("allowed %q %v", name, err)
		}
	}
	for _, name := range []string{"a.DB", "b/x.db-WaL", "q.db-shm", "data.sqlite", "a/b/x.sqlite3", "settings", "X/Settings/sub/file", ".env", "b/.ENV.local", "tmp/s.key", "TMP/a/b/S2.Key", "x[0]", "deep/Octact/keys", "PRIVATE/a", "private", ".Octact/abc"} {
		if _, err := g.Pin("/data", name, Write); err != Protected {
			t.Errorf("protection %q %v", name, err)
		}
	}
	for _, name := range []string{"abc.db.txt", "x0", "tmp/foo/ss.key2", "tmps/s.key", "settings2", "private2/abc", ".environ"} {
		if err := g.protect("/", "data", name); err != nil {
			t.Errorf("overmatch %q", name)
		}
	}
	if _, err := g.Pin("/else", "doc", Sync); err != Denied {
		t.Fatal(err)
	}
	if _, err := g.Pin("/data2", "x", Read); err != Denied {
		t.Fatal(err)
	}
	if _, err := g.Pin("/data", "x", 0); err != Denied {
		t.Fatal(err)
	}
	p, err := g.Pin("/else", "doc", Read)
	if err != nil {
		t.Fatal(err)
	}
	p.Close()
	if p.Recheck() != Denied {
		t.Fatal("closed pin")
	}
	for _, name := range []string{"中文 😀/CAFÉ.txt", "中文 😀/cafe\u0301.txt"} {
		if _, err := g.Pin("/data", name, Read); err != Conflict {
			t.Fatal("alias", err)
		}
	}
}

func TestRecheckAndPrivateIdentity(t *testing.T) {
	v, c := tree()
	g, err := New(v, c)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	data := v.children["data"]
	data.children["alias"] = data.children["private"]
	if _, err := g.Pin("/data", "alias", Read); err != Protected {
		t.Fatal("alias", err)
	}
	data.children["mount"] = dir(20)
	data.children["mount"].id.Volume = 2
	if _, err := g.Pin("/data", "mount", Read); err != Denied {
		t.Fatal("mount", err)
	}
	const file = "中文 😀/café.txt"
	pin, err := g.Pin("/data", file, Sync)
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	if err := pin.Recheck(); err != nil {
		t.Fatal(err)
	}
	folder := data.children["中文 😀"]
	folder.children["cafe\u0301.txt"] = dir(10)
	if pin.Recheck() != Conflict {
		t.Fatal("collision")
	}
	delete(folder.children, "cafe\u0301.txt")
	folder.children["café.txt"] = dir(11)
	if pin.Recheck() != Denied {
		t.Fatal("leaf replaced")
	}
	data.children["中文 😀"] = dir(12)
	if pin.Recheck() != Denied {
		t.Fatal("ancestor replaced")
	}
	v.children["data"] = dir(13)
	if pin.Recheck() != Denied {
		t.Fatal("root replaced")
	}
}

func TestRootValidation(t *testing.T) {
	v, c := tree()
	for _, p := range []string{"/", "C:\\", "//server/share", "C:relative", "/missing", "/data/中文 😀/café.txt", "/data/../else", "/data/"} {
		c.Read = []string{p}
		if _, err := New(v, c); err != Denied {
			t.Errorf("%q %v", p, err)
		}
	}
	c.Read = []string{"/data/private"}
	if _, err := New(v, c); err != Protected {
		t.Fatal(err)
	}
	if vol, p, err := absolute("e:\\中文 😀\\a"); err != nil || vol != "E:/" || p != "中文 😀/a" {
		t.Fatal(vol, p, err)
	}
	c.Private.Keys = ""
	if _, err := New(v, c); err != Denied {
		t.Fatal("missing protected location")
	}
}

func FuzzSegments(f *testing.F) {
	for _, s := range []string{"路径/😀", "a//b", "C:/file", "x:stream", "../a", "a\u0301", "\xff"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if validate(s, false) == nil && validate(s, true) != nil {
			t.Fatal("inconsistent literal")
		}
	})
}

func TestNewLeaf(t *testing.T) {
	v, c := tree()
	g, err := New(v, c)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if _, err := g.PinNew("/data", "new", Read); err != Denied {
		t.Fatal(err)
	}
	if _, err := g.PinNew("/data", "new.db", Sync); err != Protected {
		t.Fatal(err)
	}
	p, err := g.PinNew("/data", "new", Sync)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.Recheck(); err != nil {
		t.Fatal(err)
	}
	v.children["data"].children["new"] = dir(100)
	if p.Recheck() != Denied {
		t.Fatal("preempted creation")
	}
}
