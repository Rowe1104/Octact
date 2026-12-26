// Package pathguard pins existing filesystem objects for managed file operations.
// The caller owns each Pin and closes it before closing the immutable Guard.
// Recheck alone never authorizes reopening a pathname or an unguarded rename.
package pathguard

import (
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

const (
	Denied    protocol.Code = "ERR_POLICY_PATH_DENIED"
	Protected protocol.Code = "ERR_PATH_PROTECTED"
	Conflict  protocol.Code = "ERR_CASE_CONFLICT"
)

type Access uint8

const (
	Read Access = 1 << iota
	Write
	Sync = Read | Write
)

// Private is trusted installation metadata, never supplied by a caller or
// policy override. All roots must be provisioned before enabling file access.
type Private struct{ Install, Config, Credentials, Keys, Pairing, Audit, Requests, Staging, Recovery string }
type Config struct {
	Read, Write, Globs []string
	Private            Private
}

type Guard struct {
	staging             ports.Handle
	readRoots, patterns []string
	fs                  ports.FileSystem
	roots               map[string]*root
	private             map[ports.Identity]bool
	pins                []ports.Handle
	blocked             []string
	globs               [][]string
}
type root struct {
	access Access
	chain  []ports.Handle
}

func fold(s string) string { return norm.NFC.String(cases.Fold().String(norm.NFC.String(s))) }

func validate(s string, glob bool) error {
	if len(s) > 4096 || !utf8.ValidString(s) || strings.ContainsRune(s, utf8.RuneError) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return Denied
	}
	for part := range strings.SplitSeq(s, "/") {
		if part == "" || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.ContainsAny(part, "\\:<>\"|?") {
			return Denied
		}
		if strings.Contains(part, "*") && (!glob || strings.Contains(part, "**") && part != "**") {
			return Denied
		}
		base, _, _ := strings.Cut(part, ".")
		base = strings.ToUpper(strings.TrimRight(base, " "))
		switch base {
		case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
			return Denied
		}
		if (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && utf8.RuneCountInString(base[3:]) == 1 && strings.Contains("123456789¹²³", base[3:]) {
			return Denied
		}
	}
	return nil
}

func absolute(s string) (string, string, error) {
	vol := "/"
	switch {
	case strings.HasPrefix(s, vol):
		s = s[1:]
	case len(s) > 2 && s[1] == ':' && (s[2] == '/' || s[2] == '\\') && (s[0] >= 'A' && s[0] <= 'Z' || s[0] >= 'a' && s[0] <= 'z'):
		vol = strings.ToUpper(s[:2]) + "/"
		s = strings.ReplaceAll(s[3:], "\\", "/")
	default:
		return "", "", Denied
	}
	return vol, s, validate(s, false)
}

// Dynamic programming bounds the cost of consecutive ** segments. A match
// against a directory component protects all of its descendants.
func matches(pattern, names []string) bool {
	row := make([]bool, len(names)+1)
	row[0] = true
	for _, p := range pattern {
		if p == "**" {
			for i := range names {
				row[i+1] = row[i+1] || row[i]
			}
			continue
		}
		for i := len(names) - 1; i >= 0; i-- {
			ok, _ := path.Match(p, names[i])
			row[i+1] = row[i] && ok
		}
		row[0] = false
	}
	for _, hit := range row {
		if hit {
			return true
		}
	}
	return false
}

func (g *Guard) protect(vol, base, rel string) error {
	all := base
	if rel != "" {
		all += "/" + rel
	}
	full := fold(vol + all)
	for _, p := range g.blocked {
		if full == p || strings.HasPrefix(full, p+"/") {
			return Protected
		}
	}
	names := strings.Split(fold(all), "/")
	for _, name := range names {
		if name == "octact" || name == ".octact" {
			return Protected
		}
	}
	// Enforce the same rule under nested grants, including ancestors of
	// the selected root. A narrower root cannot hide a protected prefix.
	for _, glob := range g.globs {
		if matches(glob, names) {
			return Protected
		}
	}
	return nil
}

func New(fs ports.FileSystem, c Config) (*Guard, error) {
	if fs == nil || len(c.Globs) > 64 || len(c.Read) > 64 || len(c.Write) > 64 {
		return nil, Denied
	}
	g := &Guard{readRoots: slices.Clone(c.Read), patterns: slices.Clone(c.Globs), fs: fs, roots: make(map[string]*root), private: make(map[ports.Identity]bool)}
	for _, p := range append([]string{"**/*.db", "**/*.db-wal", "**/*.db-shm", "**/*.sqlite", "**/*.sqlite3", "**/settings/**", "**/.env", "**/.env.*"}, c.Globs...) {
		if validate(p, true) != nil {
			return nil, Denied
		}
		parts := strings.Split(strings.NewReplacer("[", "\\[", "]", "\\]").Replace(fold(p)), "/")
		if parts[0] != "**" {
			parts = append([]string{"**"}, parts...)
		}
		g.globs = append(g.globs, parts)
	}
	d := c.Private
	for _, p := range []string{d.Staging, d.Install, d.Config, d.Credentials, d.Keys, d.Pairing, d.Audit, d.Requests, d.Recovery} {
		v, s, err := absolute(p)
		if err != nil {
			g.Close()
			return nil, err
		}
		k := fold(v + s)
		if slices.Contains(g.blocked, k) {
			continue
		}
		chain, err := g.walk(v, s, true)
		if err != nil {
			g.Close()
			return nil, err
		}
		g.blocked = append(g.blocked, k)
		g.private[last(chain).ID()] = true
		if p == d.Staging {
			g.staging = last(chain)
		}
		g.pins = append(g.pins, chain...)
	}
	for _, list := range []struct {
		names  []string
		access Access
	}{{c.Read, Read}, {c.Write, Write}} {
		for _, p := range list.names {
			v, s, err := absolute(p)
			if err == nil {
				err = g.protect(v, s, "")
			}
			if err != nil {
				g.Close()
				return nil, err
			}
			if r := g.roots[v+s]; r != nil {
				r.access |= list.access
				continue
			}
			chain, err := g.walk(v, s, false)
			if err != nil {
				g.Close()
				return nil, err
			}
			g.roots[v+s] = &root{list.access, chain}
		}
	}
	return g, nil
}

func last(c []ports.Handle) ports.Handle { return c[len(c)-1] }
func release(chain []ports.Handle) {
	for i := len(chain) - 1; i >= 0; i-- {
		chain[i].Close()
	}
}

func (g *Guard) Close() {
	for _, r := range g.roots {
		release(r.chain)
	}
	release(g.pins)
	g.pins = nil
	g.roots = nil
}

func (g *Guard) walk(vol, s string, private bool) ([]ports.Handle, error) {
	h, err := g.fs.Volume(vol)
	if err != nil {
		return nil, Denied
	}
	chain := []ports.Handle{h}
	for part := range strings.SplitSeq(s, "/") {
		h, err = g.child(h, part, private)
		if err != nil {
			release(chain)
			return nil, err
		}
		chain = append(chain, h)
	}
	if !h.ID().Directory {
		release(chain)
		return nil, Denied
	}
	return chain, nil
}

func (g *Guard) child(h ports.Handle, name string, private bool) (ports.Handle, error) {
	return g.lookup(h, name, private, false, false)
}

func (g *Guard) lookup(h ports.Handle, name string, private, absent, readable bool) (ports.Handle, error) {
	if !h.ID().Directory {
		return nil, Denied
	}
	names, err := h.Names()
	if err != nil {
		return nil, Denied
	}
	expected := fold(name)
	found := false
	for _, actual := range names {
		if fold(actual) == expected || strings.EqualFold(norm.NFC.String(actual), norm.NFC.String(name)) {
			if actual != name || found {
				return nil, Conflict
			}
			found = true
		}
	}
	// A name absent from enumeration may be an 8.3 alias. Never accept it.
	var next ports.Handle
	if readable {
		parent, ok := h.(ports.ReadParent)
		if !ok {
			return nil, Denied
		}
		next, err = parent.ReadChild(name)
	} else {
		next, err = h.Child(name)
	}
	if errors.Is(err, ports.ErrLocked) {
		return nil, protocol.Code("ERR_IO")
	}
	if absent {
		if err == nil {
			next.Close()
			return nil, Denied
		}
		if !found && errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, Denied
	}
	if err != nil {
		return nil, Denied
	}
	if !private && g.private[next.ID()] {
		next.Close()
		return nil, Protected
	}
	if !found || next.ID().Volume != h.ID().Volume {
		next.Close()
		return nil, Denied
	}
	return next, nil
}

type Pin struct {
	rootOnly         bool
	g                *Guard
	base, rel        string
	absent, readable bool
	access           Access
	chain            []ports.Handle
}

func (p *Pin) Close() { release(p.chain); p.chain = nil }

// Borrowed handles remain owned by the Guard or Pin. For a PinNew, Target
// is nil and Parent is the directory in which absence was checked.
func (g *Guard) Staging() ports.Handle            { return g.staging }
func (g *Guard) IsPrivate(id ports.Identity) bool { return g.private[id] }
func ValidateRelative(name string) error          { return validate(name, false) }
func (p *Pin) Target() ports.Handle {
	if p.absent {
		return nil
	}
	return last(p.chain)
}
func (p *Pin) Parent() ports.Handle {
	if p.absent {
		return last(p.chain)
	}
	return p.chain[len(p.chain)-2]
}
func (p *Pin) Chain() []ports.Identity {
	ids := make([]ports.Identity, len(p.chain))
	for i, h := range p.chain {
		ids[i] = h.ID()
	}
	return ids
}

// CheckName is lexical only, including for descendants of planned directories.
func (g *Guard) CheckName(base, rel string) error {
	v, s, err := absolute(base)
	if err != nil || validate(rel, false) != nil {
		return Denied
	}
	return g.protect(v, s, rel)
}

func (g *Guard) Root(base string, a Access) (*Pin, error) {
	return g.pin(base, "", a, false, false, true)
}

// Pin checks both the configured grant and the current volume-to-root
// identity chain. Sync requires both grants on this root.
func (g *Guard) Pin(base, rel string, a Access) (*Pin, error) {
	return g.pin(base, rel, a, false, false, false)
}

// PinNew proves absence under an existing pinned parent. The actual
// publisher must still use an exclusive, no-replace handle operation.
func (g *Guard) PinNew(base, rel string, a Access) (*Pin, error) {
	if a&Write == 0 {
		return nil, Denied
	}
	return g.pin(base, rel, a, true, false, false)
}

func (g *Guard) pin(base, rel string, a Access, absent, readable, rootOnly bool) (*Pin, error) {
	v, s, err := absolute(base)
	if err != nil || (!rootOnly && validate(rel, false) != nil) || a == 0 || a&^Sync != 0 {
		return nil, Denied
	}
	if err = g.protect(v, s, rel); err != nil {
		return nil, err
	}
	var grants []*root
	var have Access
	for key, r := range g.roots {
		if v+s == key || strings.HasPrefix(v+s, key+"/") {
			grants = append(grants, r)
			have |= r.access
		}
	}
	if have&a != a {
		return nil, Denied
	}
	chain, err := g.walk(v, s, false)
	if err != nil {
		return nil, err
	}
	for _, r := range grants {
		for i, h := range r.chain {
			if h.ID() != chain[i].ID() {
				release(chain)
				return nil, Denied
			}
		}
	}
	p := &Pin{g: g, base: base, rel: rel, access: a, chain: chain, absent: absent, readable: readable}
	if rootOnly {
		p.rootOnly = true
		return p, nil
	}
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		h, err := g.lookup(last(p.chain), part, false, absent && i == len(parts)-1, readable && i == len(parts)-1)
		if err != nil {
			p.Close()
			return nil, err
		}
		if h != nil {
			p.chain = append(p.chain, h)
		}
	}
	return p, nil
}

// PinRead resolves an absolute name against exactly the read policy used
// to provision this Guard. Select the most specific whole-component grant.
// Files are opened for data access in the guarded walk, never by name later.
func (g *Guard) PinRead(name string, roots, globs []string, directory bool) (*Pin, error) {
	if g == nil || !slices.Equal(g.readRoots, roots) || !slices.Equal(g.patterns, globs) {
		return nil, Denied
	}
	v, s, err := absolute(name)
	if err != nil {
		return nil, err
	}
	var base string
	for candidate, r := range g.roots {
		if r.access&Read != 0 && len(candidate) > len(base) && (v+s == candidate || strings.HasPrefix(v+s, candidate+"/")) {
			base = candidate
		}
	}
	if base == "" {
		// Report an ambiguous root spelling without granting access by fold.
		normalized := fold(v + s)
		for candidate, r := range g.roots {
			if r.access&Read != 0 && (normalized == fold(candidate) || strings.HasPrefix(normalized, fold(candidate)+"/")) {
				return nil, Conflict
			}
		}
		return nil, Denied
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(v+s, base), "/")
	if !directory && rel == "" {
		return nil, Denied
	}
	p, err := g.pin(base, rel, Read, false, !directory, rel == "")
	if err != nil {
		return nil, err
	}
	if p.ID().Directory != directory {
		p.Close()
		return nil, Denied
	}
	return p, nil
}

func (p *Pin) ID() ports.Identity { return last(p.chain).ID() }

// Reader borrows the pinned file. Only Pin.Close releases it.
func (p *Pin) Reader() (ports.ReadFile, error) {
	if !p.readable || len(p.chain) == 0 {
		return nil, Denied
	}
	f, ok := last(p.chain).(ports.ReadFile)
	if !ok {
		return nil, Denied
	}
	return f, nil
}

// Recheck rejects replacement of any ancestor, the target or its aliases.
// Consumers must still exclude concurrent mutations and operate relative
// to the held handles. There is no path-based commit fallback.
func (p *Pin) Recheck() error {
	if len(p.chain) == 0 {
		return Denied
	}
	fresh, err := p.g.pin(p.base, p.rel, p.access, p.absent, p.readable, p.rootOnly)
	if err != nil {
		return err
	}
	defer fresh.Close()
	for i, h := range p.chain {
		if h.ID() != fresh.chain[i].ID() {
			return Denied
		}
	}
	return nil
}
