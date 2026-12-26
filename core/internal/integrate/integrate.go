package integrate

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	p "octact/core/internal/protocol"
	"octact/core/ports"
)

// Only absent values are claimed. Existing user entries are never adopted.
type metadata struct {
	Version                                                                int
	Client, PathHash, OriginalSHA256, AppliedSHA256, EntrySHA256, Fragment string
	OriginalSecurity                                                       ports.Security
	CreatedSection                                                         bool
	Previous                                                               any
}

func Run(ctx context.Context, h ports.Host, client, mode string) (object, error) {
	rel, ok := paths[client]
	if !ok || mode != "preview" && mode != "apply" && mode != "remove" {
		return nil, p.ErrParams
	}
	home, override := os.LookupEnv("OCTACT_INTEGRATION_HOME")
	if !override {
		home, _ = os.UserHomeDir()
	}
	if !filepath.IsAbs(home) || filepath.Clean(home) != home || filepath.Dir(home) == home {
		return nil, denied
	}
	path := filepath.Join(home, rel)
	file := filepath.Base(path)
	dir, e := pin(h, filepath.Dir(path))
	if e != nil {
		return nil, e
	}
	defer dir.close()
	old, e := dir.read(file)
	if e != nil {
		return nil, e
	}
	if !old.exists() {
		return nil, p.Code("ERR_UNAVAILABLE")
	}
	doc, e := parse(client, old.raw)
	if e != nil {
		return nil, e
	}
	exe, e := os.Executable()
	if e != nil || !filepath.IsAbs(exe) {
		return nil, ioErr
	}
	entry := object{"command": exe, "args": []string{"mcp"}}
	current, exists := doc.servers["octact"]
	same := exists && digestValue(current) == digestValue(entry)
	if mode == "preview" {
		changes := []object{}
		if !exists {
			changes = append(changes, object{"key": doc.key + ".octact", "action": "add"})
		}
		return object{"client": client, "changes": changes, "conflict": exists && !same}, nil
	}
	// An installation-scoped, owner-only policy selects approved v1 adapters.
	// No environment setting can skip review or grant other Octact rights.
	root := filepath.Join(home, ".octact")
	state, e := pin(h, root)
	if e != nil {
		return nil, p.Code("ERR_SCOPE_DENIED")
	}
	defer state.close()
	scope, e := state.read("integrations.json")
	if e != nil || !scope.exists() || h.CheckFile(filepath.Join(root, "integrations.json")) != nil {
		return nil, p.Code("ERR_SCOPE_DENIED")
	}
	approved, e := p.ParseObject(scope.raw)
	if e != nil || approved["version"] != json.Number("1") {
		return nil, version
	}
	clients, ok := approved["clients"].(object)
	if !ok || clients[client] != true {
		return nil, p.Code("ERR_SCOPE_DENIED")
	}
	name := client + ".ownership.json"
	journal, e := state.read(name)
	if e != nil {
		return nil, e
	}
	var m metadata
	if journal.exists() {
		if _, e = p.ParseObject(journal.raw); e != nil || json.Unmarshal(journal.raw, &m) != nil || m.Version != 1 || m.Client != client || m.PathHash != digest([]byte(path)) || m.Previous != nil || !exists || m.EntrySHA256 != digestValue(current) {
			return nil, conflict
		}
	}
	if exists && !same && (!journal.exists() || mode == "apply") {
		return nil, conflict
	}
	unchanged := object{"client": client, "changed": false}
	if mode == "remove" && !journal.exists() {
		return unchanged, nil
	}
	if mode == "apply" && same {
		return unchanged, nil
	}
	var next []byte
	if mode == "apply" {
		pos, fragment, e := doc.insert(entry)
		if e != nil {
			return nil, e
		}
		next = append(next, old.raw[:pos]...)
		next = append(next, fragment...)
		next = append(next, old.raw[pos:]...)
		m = metadata{Version: 1, Client: client, PathHash: digest([]byte(path)), OriginalSHA256: digest(old.raw), OriginalSecurity: old.sec, AppliedSHA256: digest(next), EntrySHA256: digestValue(entry), Fragment: string(fragment), CreatedSection: doc.servers == nil}
	} else {
		next, e = doc.remove(m)
		if e != nil {
			return nil, e
		}
		if digest(old.raw) == m.AppliedSHA256 && digest(next) != m.OriginalSHA256 {
			return nil, conflict
		}
	}
	if len(next) > limit {
		return nil, p.ErrLimit
	}
	after, e := parse(client, next)
	if e != nil {
		return nil, e
	}
	before, e := parse(client, old.raw)
	if e != nil {
		return nil, e
	}
	if mode == "apply" {
		if digestValue(after.servers["octact"]) != digestValue(entry) {
			return nil, conflict
		}
		delete(after.servers, "octact")
		if m.CreatedSection {
			delete(after.root, after.key)
		}
	} else {
		if _, exists := after.servers["octact"]; exists {
			return nil, conflict
		}
		delete(before.servers, "octact")
		if m.CreatedSection && len(before.servers) == 0 {
			delete(before.root, before.key)
		}
	}
	if !reflect.DeepEqual(before.root, after.root) {
		return nil, conflict
	}
	if strings.ContainsAny(path+exe, "\r\n") || !h.Review(ctx, "integrate "+mode, client+" "+path+" "+exe+" mcp") || ctx.Err() != nil {
		return nil, p.Code("ERR_SCOPE_DENIED")
	}
	lock, e := h.Lock(filepath.Join(root, client+".lock"))
	if e != nil {
		return nil, conflict
	}
	defer lock.Close()
	if !dir.matches(file, old) || !state.matches(name, journal) || !state.matches("integrations.json", scope) {
		return nil, conflict
	}
	if mode == "apply" {
		raw, _ := json.Marshal(m)
		journal, e = state.stage(name, raw, nil)
		if e != nil {
			return nil, e
		}
	}
	e = dir.replace(file, old, next, func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !state.matches(name, journal) {
			return conflict
		}
		if mode == "remove" {
			return state.erase(name, journal)
		}
		return nil
	})
	if e != nil {
		if mode == "apply" && e != rollback && state.erase(name, journal) != nil {
			return nil, rollback
		}
		return nil, e
	}
	return object{"client": client, "changed": !bytes.Equal(old.raw, next)}, nil
}
