package syncprov

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"octact/core/internal/pathguard"
	"octact/core/internal/protocol"
)

func TestCanonicalManifest(t *testing.T) {
	const zero = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	items := []Item{{Kind: "dir", Path: "a & b"}, {Kind: "file", Path: "中\u2028😀", Executable: true, SHA256: zero}}
	canonical := "[" + "{\"kind\":\"dir\",\"path\":\"a & b\"}," +
		"{\"executable\":true,\"kind\":\"file\",\"path\":\"中\u2028😀\",\"sha256\":\"" + zero + "\",\"size\":0}]"
	if revision(items) != fmt.Sprintf("%x", sha256.Sum256([]byte(canonical))) || revision(nil) != "4f53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945" {
		t.Fatal("JCS byte ordering or escaping")
	}
	call, err := protocol.Bind([]byte("{\"jsonrpc\":\"2.0\",\"id\":\"m\",\"method\":\"sync.manifest\",\"params\":{\"timeout_ms\":1,\"payload\":{\"root\":\"/data\"}}}"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": "m", "result": Manifest{Items: items, Revision: revision(items)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = call.DecodeResponse(raw); err != nil {
		t.Fatal(err)
	}
}

func TestDeltaBounds(t *testing.T) {
	h := strings.Repeat("a", 64)
	file := Item{Path: "a", Kind: "file", Size: maxBytes, SHA256: h}
	dir := func(path string) Item { return Item{Kind: "dir", Path: path} }
	for _, tc := range []struct {
		items []Item
		bytes int64
		want  error
	}{
		{[]Item{file}, maxBytes, nil},
		{[]Item{file}, 0, Mismatch},
		{[]Item{file, dir("a/b")}, maxBytes, protocol.ErrParams},
		{[]Item{dir("A/x"), dir("a/y")}, 0, pathguard.Conflict},
		{[]Item{dir("e\u0301")}, 0, pathguard.Conflict},
		{[]Item{dir("a/../b")}, 0, pathguard.Denied},
		{[]Item{dir(strings.Repeat("a", 1025))}, 0, protocol.ErrLimit},
		{make([]Item, 1025), 0, protocol.ErrLimit},
		{[]Item{{Kind: "link", Path: "link"}}, 0, protocol.ErrParams},
	} {
		d := Delta{Revision: h, Changes: tc.items, Bytes: tc.bytes, SHA256: h}
		if got := d.validate(); got != tc.want {
			t.Errorf("got %v want %v", got, tc.want)
		}
	}
	var dst bytes.Buffer
	w := fileWriter{&dst, 1}
	if n, err := w.Write([]byte("xx")); err != Mismatch || n != 0 || dst.Len() != 0 {
		t.Fatal("source growth")
	}
}
