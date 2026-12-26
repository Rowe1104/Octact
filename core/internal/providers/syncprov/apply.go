package syncprov

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"

	"octact/core/internal/pathguard"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

type Result struct {
	Matched  []string `json:"matched"`
	Revision string   `json:"revision"`
}

// Reserve must durably claim this exact authenticated request in the runtime
// ledger. Return nil only for a fresh claim. The caller records the terminal
// result and resolves duplicates via request_status, never via re-execution.
type Reserve func(context.Context, string, string, Delta) error

var uuid = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")

type operation struct {
	Change                   Item
	Parent, Fresh, Original  ports.Identity
	Previous                 Item
	OldSecurity, NewSecurity ports.Security
}

type journal struct {
	Base  string
	Chain []ports.Identity
	Ops   []operation
}

type transaction struct {
	*Engine
	journal
	dir  ports.Handle
	name string
}

func entry(dir ports.Handle, name string, id ports.Identity) ports.Entry {
	return ports.Entry{Dir: dir, Name: name, Expected: id}
}

func absent(dir ports.Handle, name string) ports.Entry { return entry(dir, name, ports.Identity{}) }
func staged(j int) string                              { return "new-" + strconv.Itoa(j) }
func backup(j int) string                              { return "old-" + strconv.Itoa(j) }
func discarded(j int) string                           { return "undo-" + strconv.Itoa(j) }

func identity(dir ports.Handle, name string) (ports.Identity, error) {
	h, err := dir.Child(name)
	if err != nil {
		return ports.Identity{}, err
	}
	defer h.Close()
	return h.ID(), nil
}

// Apply consumes exactly one bounded stream. The runtime must arrange
// for blocked stream reads to unblock when the request is cancelled.
func (e *Engine) Apply(ctx context.Context, t Ticket, id, base string, d Delta, stream io.Reader, reserve Reserve) (Result, error) {
	gate := e.gate(ctx, t, true)
	l, err := e.acquire(base, true, gate)
	if err != nil {
		return Result{}, err
	}
	defer e.release(l)
	if reserve == nil || !uuid.MatchString(id) || stream == nil {
		return Result{}, protocol.ErrParams
	}
	d.Changes = slices.Clone(d.Changes)
	if err = d.validate(); err != nil {
		return Result{}, err
	}
	for _, i := range d.Changes {
		if err = e.guard.CheckName(base, i.Path); err != nil {
			return Result{}, err
		}
	}
	claim := d
	claim.Changes = slices.Clone(d.Changes)
	if err = reserve(ctx, id, base, claim); err != nil {
		return Result{}, safe(err)
	}
	tr, err := e.scan(base, l.root, gate)
	if err != nil {
		return Result{}, err
	}
	if tr.Revision != d.Revision {
		return Result{}, Busy
	}
	stage := e.guard.Staging()
	if stage.ID().Volume != l.root.Target().ID().Volume {
		return Result{}, IO
	}
	available, err := e.fs.Available(stage)
	if err != nil || available < uint64(d.Bytes)+uint64(len(d.Changes))*8192+65536 {
		return Result{}, IO
	}
	if err = gate(); err != nil {
		return Result{}, err
	}
	tx := &transaction{Engine: e, name: "tx-" + rand.Text(), journal: journal{Base: base, Chain: l.chain}}
	if _, err = e.fs.Create(absent(stage, tx.name), ports.CreateOptions{Directory: true, Private: true}); err != nil {
		return Result{}, IO
	}
	tx.dir, err = stage.Child(tx.name)
	if err != nil {
		return Result{}, IO
	}
	defer tx.closeDir()
	if !tx.dir.ID().Directory || tx.dir.ID().Volume != stage.ID().Volume {
		return Result{}, IO
	}

	result, err := tx.run(l, tr, d, stream, gate)
	if err != Rollback {
		if cleanErr := tx.cleanup(); cleanErr != nil {
			// An unretired intent must never be replayed against a later write.
			tx.mu.Lock()
			tx.fenced = true
			tx.mu.Unlock()
			return Result{}, cleanErr
		}
	}
	return result, err
}

func (tx *transaction) run(l *lease, tr *tree, d Delta, stream io.Reader, gate check) (Result, error) {
	pins := make([]*pathguard.Pin, 0, len(d.Changes))
	defer func() {
		for _, p := range pins {
			p.Close()
		}
	}()
	h := sha256.New()
	data := io.TeeReader(checkedReader{stream, gate}, h)
	dirs := map[string]ports.Identity{"": l.root.Target().ID()}
	existing, _, err := validate(tr.Items)
	if err != nil {
		return Result{}, err
	}
	for j, i := range d.Changes {
		if err := gate(); err != nil {
			return Result{}, err
		}
		if err := existing.add(i); err != nil {
			return Result{}, err
		}
		op := operation{Change: i}
		old, exists := tr.nodes[i.Path]
		par := parent(i.Path)
		pending := false
		if id, ok := dirs[par]; ok {
			op.Parent = id
			pending = par != ""
		} else {
			n, ok := tr.nodes[par]
			if !ok || !n.id.Directory {
				for ancestor := par; ancestor != ""; ancestor = parent(ancestor) {
					if old, found := existing[fold(ancestor)]; found && old.Path != ancestor {
						return Result{}, pathguard.Conflict
					}
				}
				return Result{}, protocol.ErrParams
			}
			op.Parent = n.id
		}
		if exists {
			if old.item.Kind != i.Kind || i.Kind == "dir" {
				return Result{}, protocol.ErrParams
			}
			op.Original, op.Previous = old.id, old.item
		}
		if !pending {
			p, err := tx.pin(op)
			if err != nil {
				return Result{}, err
			}
			pins = append(pins, p)
			if exists {
				src := entry(p.Parent(), path.Base(i.Path), op.Original)
				current, meta, err := tx.hashFile(src, true, nil, gate)
				if err != nil {
					return Result{}, err
				}
				current.Path = i.Path
				if current != old.item {
					return Result{}, Busy
				}
				op.OldSecurity = meta
			}
		}
		if err := tx.stage(j, &op, data, gate); err != nil {
			return Result{}, err
		}
		if i.Kind == "dir" {
			dirs[i.Path] = op.Fresh
		}
		tx.Ops = append(tx.Ops, op)
	}
	var tail [1]byte
	n, err := data.Read(tail[:])
	if n != 0 || err == nil {
		return Result{}, Mismatch
	}
	if err != io.EOF {
		return Result{}, safe(err)
	}
	if hex.EncodeToString(h.Sum(nil)) != d.SHA256 {
		return Result{}, Mismatch
	}

	current, err := tx.scan(tx.Base, l.root, gate)
	if err != nil {
		return Result{}, err
	}
	if current.Revision != d.Revision {
		return Result{}, Busy
	}
	for _, p := range pins {
		if err := p.Recheck(); err != nil {
			return Result{}, err
		}
	}
	// Release leaf delete-denying handles before native replacement. Re-pin
	// each entry immediately before its turn, retaining parent handles.
	for _, p := range pins {
		p.Close()
	}
	if err = gate(); err != nil {
		return Result{}, err
	}
	if err = l.root.Recheck(); err != nil {
		return Result{}, err
	}
	if err = tx.prepare(); err != nil {
		return Result{}, err
	}
	result, err := tx.commit(l, gate)
	if err != nil {
		if !tx.undo() {
			return Result{}, tx.quarantine()
		}
		return Result{}, err
	}
	if err = tx.record("committed", []byte("committed"), gate); err != nil {
		// A failed namespace flush may have published the decision. Roll back
		// only when its absence is certain.
		if _, probe := identity(tx.dir, "committed"); errors.Is(probe, fs.ErrNotExist) && tx.undo() {
			return Result{}, err
		}
		return Result{}, tx.quarantine()
	}
	return result, nil
}

func (tx *transaction) pin(op operation) (*pathguard.Pin, error) {
	var p *pathguard.Pin
	var err error
	if op.Original == (ports.Identity{}) {
		p, err = tx.guard.PinNew(tx.Base, op.Change.Path, pathguard.Sync)
	} else {
		p, err = tx.guard.Pin(tx.Base, op.Change.Path, pathguard.Sync)
	}
	if err != nil {
		return nil, err
	}
	if p.Parent().ID() != op.Parent || p.Target() != nil && p.Target().ID() != op.Original {
		p.Close()
		return nil, Busy
	}
	return p, nil
}

func (tx *transaction) stage(j int, op *operation, r io.Reader, gate check) error {
	i := op.Change
	opt := ports.CreateOptions{Directory: i.Kind == "dir", Executable: i.Executable}
	if op.Original != (ports.Identity{}) {
		opt.Preserve = &op.OldSecurity
	}
	name := staged(j)
	f, err := tx.fs.Create(absent(tx.dir, name), opt)
	if err != nil {
		return IO
	}
	if f != nil {
		n, err := io.CopyN(f, r, i.Size)
		if err == nil {
			err = f.Sync()
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF || err == nil && n != i.Size {
			return Mismatch
		}
		if err != nil {
			return safe(err)
		}
	}
	op.Fresh, err = identity(tx.dir, name)
	if err != nil || op.Fresh.Directory != opt.Directory || op.Fresh.Volume != op.Parent.Volume {
		return IO
	}
	if opt.Directory {
		op.NewSecurity, err = tx.dirSecurity(entry(tx.dir, name, op.Fresh))
		return err
	}
	item, s, err := tx.hashFile(entry(tx.dir, name, op.Fresh), true, nil, gate)
	if err != nil {
		return err
	}
	item.Path = i.Path
	if item != i {
		return Mismatch
	}
	op.NewSecurity = s
	if opt.Preserve != nil {
		old := op.OldSecurity
		if old.Principals != s.Principals || old.Owner != s.Owner || old.Group != s.Group || old.Mode&^0111 != s.Mode&^0111 {
			return IO
		}
		op.NewSecurity.Descriptor = old.Descriptor
	}
	return nil
}

func (tx *transaction) parentPin(op operation) (*pathguard.Pin, error) {
	par := parent(op.Change.Path)
	var p *pathguard.Pin
	var err error
	if par == "" {
		p, err = tx.guard.Root(tx.Base, pathguard.Sync)
	} else {
		p, err = tx.guard.Pin(tx.Base, par, pathguard.Sync)
	}
	if err != nil {
		return nil, err
	}
	if p.Target().ID() != op.Parent {
		p.Close()
		return nil, Busy
	}
	return p, nil
}

func (tx *transaction) publish(j int, op operation, gate check) error {
	parent, err := tx.parentPin(op)
	if err != nil {
		return err
	}
	defer parent.Close()
	pin, err := tx.pin(op)
	if err != nil {
		return err
	}
	dest := entry(parent.Target(), path.Base(op.Change.Path), op.Original)
	if op.Original != (ports.Identity{}) {
		err = tx.verify(dest, op.Previous, op.OldSecurity, gate)
	}
	if err == nil {
		err = pin.Recheck()
	}
	pin.Close()
	if err != nil {
		return err
	}
	if err = gate(); err != nil {
		return err
	}
	if tx.fs.Publish(entry(tx.dir, staged(j), op.Fresh), dest, backup(j)) != nil {
		return IO
	}
	if op.Original != (ports.Identity{}) {
		if err := tx.verify(entry(tx.dir, backup(j), op.Original), op.Previous, op.OldSecurity, gate); err != nil {
			return err
		}
	}
	dest.Expected = op.Fresh
	return tx.verify(dest, op.Change, op.NewSecurity, gate)
}

func (tx *transaction) dirSecurity(e ports.Entry) (ports.Security, error) {
	f, s, err := tx.fs.Read(e, true)
	if err != nil || f.Close() != nil {
		return ports.Security{}, IO
	}
	return s, nil
}

func (tx *transaction) verify(e ports.Entry, want Item, meta ports.Security, gate check) error {
	if err := gate(); err != nil {
		return err
	}
	if want.Kind == "dir" {
		s, err := tx.dirSecurity(e)
		if err != nil || s != meta {
			return IO
		}
		return nil
	}
	i, s, err := tx.hashFile(e, true, nil, gate)
	if err != nil {
		return err
	}
	i.Path = want.Path
	if i != want {
		return Mismatch
	}
	if s != meta {
		return IO
	}
	return nil
}

func (tx *transaction) commit(l *lease, gate check) (Result, error) {
	for j, op := range tx.Ops {
		if err := l.root.Recheck(); err != nil {
			return Result{}, err
		}
		if err := tx.publish(j, op, gate); err != nil {
			return Result{}, err
		}
	}
	after, err := tx.scan(tx.Base, l.root, gate)
	if err != nil {
		return Result{}, err
	}
	result := Result{Revision: after.Revision, Matched: []string{}}
	for _, op := range tx.Ops {
		n, ok := after.nodes[op.Change.Path]
		if !ok || n.item != op.Change || n.id != op.Fresh {
			return Result{}, Mismatch
		}
		result.Matched = append(result.Matched, op.Change.Path)
	}
	return result, gate()
}
